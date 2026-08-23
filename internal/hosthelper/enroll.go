package hosthelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	ProtocolVersion           = 1
	EnrollmentReceiptFilename = "enrollment.json"
)

var ErrAlreadyEnrolled = errors.New("host helper is already enrolled")

type LocalAccount struct {
	UID      int
	Username string
	Local    bool
}

type EnrollmentPreview struct {
	InstallationID string
	AuthorizedUID  int
	Username       string
	LoopbackCIDR   string
	HelperPath     string
	Authority      string
}

type EnrollmentOptions struct {
	ReceiptRoot                string
	ReceiptPath                string
	HelperPath                 string
	ServicePath                string
	Authority                  string
	Output                     io.Writer
	LookupAccount              func(int) (LocalAccount, error)
	EffectiveUID               func() int
	OwnerUID                   func(string, os.FileInfo) (int, error)
	Approve                    func(EnrollmentPreview) error
	BeforeArtifactRegistration func() error
	ActivateService            func() error
}

type EnrollmentReceipt struct {
	InstallationID  string `json:"installation_id"`
	AuthorizedUID   int    `json:"authorized_uid"`
	LoopbackCIDR    string `json:"loopback_cidr"`
	HelperPath      string `json:"helper_path"`
	Authority       string `json:"authority"`
	ProtocolVersion int    `json:"protocol_version"`
}

func Enroll(arguments []string, options EnrollmentOptions) error {
	if options.EffectiveUID == nil || options.EffectiveUID() != 0 {
		return errors.New("host-helper enrollment requires administrator authorization")
	}
	if options.LookupAccount == nil || options.Output == nil || options.Authority == "" {
		return errors.New("host-helper enrollment dependencies are incomplete")
	}
	if !filepath.IsAbs(options.ReceiptRoot) || filepath.Clean(options.ReceiptRoot) != options.ReceiptRoot {
		return errors.New("host-helper receipt root must be clean and absolute")
	}
	for name, path := range map[string]string{"helper": options.HelperPath, "service": options.ServicePath, "receipt": options.ReceiptPath} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("host-helper %s path must be clean and absolute", name)
		}
	}
	if options.ReceiptPath != filepath.Join(options.ReceiptRoot, "receipts.json") {
		return errors.New("host-helper artifact receipt must use the fixed root receipt store")
	}
	rootInfo, err := os.Lstat(options.ReceiptRoot)
	if err != nil {
		return fmt.Errorf("inspect host-helper receipt root: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("host-helper receipt root must be a directory and not a symbolic link")
	}
	if err := validateSecureDirectory(options.ReceiptRoot, options.OwnerUID); err != nil {
		return fmt.Errorf("validate host-helper receipt root: %w", err)
	}
	artifacts, err := inspectEnrollmentArtifacts(options)
	if err != nil {
		return err
	}

	values, err := parseEnrollmentArguments(arguments)
	if err != nil {
		return err
	}
	installationID := values["--installation"]
	if !installationIDPattern.MatchString(installationID) {
		return errors.New("host-helper installation ID is invalid")
	}
	uid, err := strconv.Atoi(values["--uid"])
	if err != nil || uid < 0 || strconv.Itoa(uid) != values["--uid"] {
		return errors.New("host-helper authorized UID is invalid")
	}
	account, err := options.LookupAccount(uid)
	if err != nil || !account.Local || account.UID != uid || account.Username == "" {
		return errors.New("host-helper authorized UID does not name a local account")
	}
	loopbackCIDR, err := parseEnrollmentCIDR(values["--loopback-cidr"])
	if err != nil {
		return err
	}

	preview := EnrollmentPreview{
		InstallationID: installationID,
		AuthorizedUID:  uid,
		Username:       account.Username,
		LoopbackCIDR:   loopbackCIDR.String(),
		HelperPath:     options.HelperPath,
		Authority:      options.Authority,
	}
	if err := writeEnrollmentPreview(options.Output, preview); err != nil {
		return err
	}
	if options.Approve != nil {
		if err := options.Approve(preview); err != nil {
			return fmt.Errorf("approve host-helper enrollment: %w", err)
		}
	}
	receipt := EnrollmentReceipt{
		InstallationID:  preview.InstallationID,
		AuthorizedUID:   preview.AuthorizedUID,
		LoopbackCIDR:    preview.LoopbackCIDR,
		HelperPath:      preview.HelperPath,
		Authority:       preview.Authority,
		ProtocolVersion: ProtocolVersion,
	}
	receiptPath := filepath.Join(options.ReceiptRoot, EnrollmentReceiptFilename)
	if _, err := os.Lstat(receiptPath); err == nil {
		existing, readErr := ReadEnrollmentReceipt(receiptPath)
		if readErr != nil || existing != receipt {
			return ErrAlreadyEnrolled
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect host-helper enrollment: %w", err)
	} else if err := createEnrollmentReceipt(receiptPath, receipt); err != nil {
		if !errors.Is(err, ErrAlreadyEnrolled) {
			return err
		}
		existing, readErr := ReadEnrollmentReceipt(receiptPath)
		if readErr != nil || existing != receipt {
			return ErrAlreadyEnrolled
		}
	}
	if options.BeforeArtifactRegistration != nil {
		if err := options.BeforeArtifactRegistration(); err != nil {
			return fmt.Errorf("register host-helper service artifacts: %w", err)
		}
	}
	if err := registerEnrollmentArtifacts(options, receipt, artifacts); err != nil {
		return err
	}
	return activateEnrolledService(options.ActivateService)
}

func inspectEnrollmentArtifacts(options EnrollmentOptions) ([]artifactReceipt, error) {
	paths := []struct {
		path string
		mode os.FileMode
	}{
		{path: options.HelperPath, mode: 0o755},
		{path: options.ServicePath, mode: 0o644},
	}
	artifacts := make([]artifactReceipt, 0, len(paths))
	for _, expected := range paths {
		info, err := os.Lstat(expected.path)
		if err != nil {
			return nil, fmt.Errorf("inspect host-helper service artifact %s: %w", expected.path, err)
		}
		owner, ownerErr := pathOwnerUID(expected.path, info, options.OwnerUID)
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != expected.mode || ownerErr != nil || owner != 0 {
			return nil, fmt.Errorf("host-helper service artifact %s must be a root-owned regular %04o file and not a symbolic link", expected.path, expected.mode)
		}
		contents, err := os.ReadFile(expected.path)
		if err != nil {
			return nil, fmt.Errorf("read host-helper service artifact %s: %w", expected.path, err)
		}
		current, err := os.Lstat(expected.path)
		if err != nil || !os.SameFile(info, current) {
			return nil, fmt.Errorf("host-helper service artifact %s changed during enrollment", expected.path)
		}
		artifacts = append(artifacts, artifactReceipt{Path: expected.path, ContentDigest: digestBytes(contents)})
	}
	return artifacts, nil
}

func registerEnrollmentArtifacts(options EnrollmentOptions, receipt EnrollmentReceipt, artifacts []artifactReceipt) error {
	prefix, err := netip.ParsePrefix(receipt.LoopbackCIDR)
	if err != nil {
		return err
	}
	store, err := openReceiptStore(options.ReceiptPath, receipt.InstallationID, receipt.AuthorizedUID, prefix)
	if err != nil {
		return fmt.Errorf("open host-helper artifact receipt store: %w", err)
	}
	store.state.ServiceArtifacts = append([]artifactReceipt(nil), artifacts...)
	if err := store.save(); err != nil {
		return fmt.Errorf("register host-helper service artifacts: %w", err)
	}
	return nil
}

func activateEnrolledService(activate func() error) error {
	if activate == nil {
		return nil
	}
	if err := activate(); err != nil {
		return fmt.Errorf("activate fixed host-helper service: %w", err)
	}
	return nil
}

func ReadEnrollmentReceipt(path string) (EnrollmentReceipt, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return EnrollmentReceipt{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o600 {
		return EnrollmentReceipt{}, errors.New("host-helper enrollment receipt must be a regular 0600 file and not a symbolic link")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return EnrollmentReceipt{}, err
	}
	var receipt EnrollmentReceipt
	if err := decodeStrictBytes(data, &receipt); err != nil {
		return EnrollmentReceipt{}, fmt.Errorf("decode host-helper enrollment receipt: %w", err)
	}
	if !installationIDPattern.MatchString(receipt.InstallationID) || receipt.AuthorizedUID < 0 || receipt.ProtocolVersion != ProtocolVersion {
		return EnrollmentReceipt{}, errors.New("host-helper enrollment receipt identity is invalid")
	}
	if _, err := parseEnrollmentCIDR(receipt.LoopbackCIDR); err != nil {
		return EnrollmentReceipt{}, err
	}
	if !filepath.IsAbs(receipt.HelperPath) || filepath.Clean(receipt.HelperPath) != receipt.HelperPath || strings.TrimSpace(receipt.Authority) == "" {
		return EnrollmentReceipt{}, errors.New("host-helper enrollment receipt authority is invalid")
	}
	return receipt, nil
}

func RunEnrollmentCommand(arguments []string, stdout, stderr io.Writer) int {
	if len(arguments) == 0 || arguments[0] != "enroll" {
		_, _ = io.WriteString(stderr, "Usage: codock-host-helper enroll --installation <opaque-id> --uid <local-uid> --loopback-cidr <127/8-cidr>\n")
		return 2
	}
	options := defaultEnrollmentOptions(stdout)
	if err := Enroll(arguments[1:], options); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func RunEnrollment(arguments []string, mode InstallMode, output io.Writer) error {
	options, err := defaultEnrollmentOptionsForMode(output, mode)
	if err != nil {
		return err
	}
	return Enroll(arguments, options)
}

func parseEnrollmentArguments(arguments []string) (map[string]string, error) {
	if len(arguments) != 6 {
		return nil, errors.New("host-helper enrollment requires exactly installation, UID, and loopback CIDR arguments")
	}
	allowed := map[string]bool{"--installation": true, "--uid": true, "--loopback-cidr": true}
	values := make(map[string]string, len(allowed))
	for index := 0; index < len(arguments); index += 2 {
		name, value := arguments[index], arguments[index+1]
		if !allowed[name] || value == "" || strings.HasPrefix(value, "--") {
			return nil, fmt.Errorf("host-helper enrollment argument %q is invalid", name)
		}
		if _, exists := values[name]; exists {
			return nil, fmt.Errorf("host-helper enrollment argument %q is duplicated", name)
		}
		values[name] = value
	}
	if len(values) != len(allowed) {
		return nil, errors.New("host-helper enrollment requires installation, UID, and loopback CIDR")
	}
	return values, nil
}

func parseEnrollmentCIDR(value string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)
	loopback := netip.MustParsePrefix("127.0.0.0/8")
	reserved := netip.MustParsePrefix("127.0.0.0/16")
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() <= loopback.Bits() || !loopback.Contains(prefix.Addr()) {
		return netip.Prefix{}, errors.New("host-helper loopback CIDR must be an IPv4 prefix inside 127.0.0.0/8")
	}
	if prefix.Masked() != prefix || prefix.String() != value {
		return netip.Prefix{}, errors.New("host-helper loopback CIDR must be canonical")
	}
	if reserved.Contains(prefix.Addr()) || prefix.Contains(reserved.Addr()) {
		return netip.Prefix{}, errors.New("host-helper loopback CIDR overlaps system-reserved addresses")
	}
	return prefix, nil
}

func writeEnrollmentPreview(output io.Writer, preview EnrollmentPreview) error {
	_, err := fmt.Fprintf(output, "Codock host-helper enrollment\nUID: %d (%s)\nInstallation ID: %s\nLoopback CIDR: %s\nHelper path: %s\nAuthority: %s\n", preview.AuthorizedUID, preview.Username, preview.InstallationID, preview.LoopbackCIDR, preview.HelperPath, preview.Authority)
	return err
}

func createEnrollmentReceipt(path string, receipt EnrollmentReceipt) error {
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".codock-enrollment-*")
	if err != nil {
		return fmt.Errorf("create host-helper enrollment receipt: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Link(temporaryPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrAlreadyEnrolled
		}
		return fmt.Errorf("publish host-helper enrollment receipt: %w", err)
	}
	return syncDirectory(directory)
}

func defaultEnrollmentOptions(output io.Writer) EnrollmentOptions {
	options, _ := defaultEnrollmentOptionsForMode(output, InstallModeRelease)
	return options
}

func defaultEnrollmentOptionsForMode(output io.Writer, mode InstallMode) (EnrollmentOptions, error) {
	profile, paths, err := DefaultRuntimeProfile(mode)
	if err != nil {
		return EnrollmentOptions{}, err
	}
	return EnrollmentOptions{
		ReceiptRoot: paths.StateParent,
		ReceiptPath: paths.ReceiptPath,
		HelperPath:  paths.HelperPath,
		ServicePath: paths.ServicePath,
		Authority:   "administrator authority limited to Codock hosts, loopback, and listener operations",
		Output:      output,
		LookupAccount: func(uid int) (LocalAccount, error) {
			account, err := user.LookupId(strconv.Itoa(uid))
			if err != nil {
				return LocalAccount{}, err
			}
			actualUID, err := strconv.Atoi(account.Uid)
			if err != nil {
				return LocalAccount{}, err
			}
			return LocalAccount{UID: actualUID, Username: account.Username, Local: true}, nil
		},
		EffectiveUID:    os.Geteuid,
		ActivateService: func() error { return activateFixedService(profile, paths) },
	}, nil
}

func activateFixedService(profile RuntimeProfile, paths RuntimePaths) error {
	return activateFixedServiceWithRunner(profile, paths, func(name string, arguments ...string) ([]byte, error) {
		return exec.Command(name, arguments...).CombinedOutput()
	})
}

func activateFixedServiceWithRunner(profile RuntimeProfile, paths RuntimePaths, run func(string, ...string) ([]byte, error)) error {
	if run == nil {
		return errors.New("fixed host-helper service runner is unavailable")
	}
	if profile.GOOS == "darwin" {
		target := "system/" + profile.Namespace
		if _, err := run("/bin/launchctl", "print", target); err != nil {
			if output, err := run("/bin/launchctl", "bootstrap", "system", paths.ServicePath); err != nil {
				return fixedServiceCommandError("bootstrap fixed host-helper service", output, err)
			}
		}
		if output, err := run("/bin/launchctl", "kickstart", "-k", target); err != nil {
			return fixedServiceCommandError("start fixed host-helper service", output, err)
		}
		return nil
	}
	service := filepath.Base(paths.ServicePath)
	if output, err := run("/usr/bin/systemctl", "enable", service); err != nil {
		return fixedServiceCommandError("enable fixed host-helper service", output, err)
	}
	if output, err := run("/usr/bin/systemctl", "restart", service); err != nil {
		return fixedServiceCommandError("restart fixed host-helper service", output, err)
	}
	return nil
}

func fixedServiceCommandError(action string, output []byte, err error) error {
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, detail)
}
