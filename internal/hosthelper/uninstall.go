package hosthelper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
)

type UninstallStatus string

const (
	UninstallStatusRemoved  UninstallStatus = "removed"
	UninstallStatusResidual UninstallStatus = "residual"
)

type UninstallConflict struct {
	Resource    string `json:"resource"`
	Message     string `json:"message"`
	Remediation string `json:"remediation"`
}

type UninstallOptions struct {
	InstallMode           InstallMode
	ReceiptPath           string
	EnrollmentReceiptPath string
	HostsPath             string
	InstallationID        string
	AuthorizedUID         int
	LoopbackCIDR          netip.Prefix
	Generation            int64
	CloseListener         func(context.Context, string) error
	RemoveAliases         func(context.Context, []string) error
	BeforeReceiptRemoval  func()
}

type UninstallResult struct {
	Status         UninstallStatus     `json:"status"`
	Generation     int64               `json:"generation"`
	Removed        []string            `json:"removed"`
	Conflicts      []UninstallConflict `json:"conflicts"`
	ReceiptRemoved bool                `json:"receipt_removed"`
}

func Uninstall(ctx context.Context, options UninstallOptions) (UninstallResult, error) {
	result := UninstallResult{Status: UninstallStatusRemoved, Generation: options.Generation, Removed: []string{}, Conflicts: []UninstallConflict{}}
	if ctx == nil {
		return result, errors.New("host-helper uninstall context is required")
	}
	if err := validateUninstallOptions(options); err != nil {
		return result, err
	}
	if _, err := os.Lstat(options.ReceiptPath); errors.Is(err, os.ErrNotExist) {
		return uninstallEnrollmentOnly(options, result)
	} else if err != nil {
		return result, fmt.Errorf("inspect helper uninstall receipt: %w", err)
	}
	store, err := openReceiptStore(options.ReceiptPath, options.InstallationID, options.AuthorizedUID, options.LoopbackCIDR)
	if err != nil {
		return result, err
	}
	if store.state.PendingHosts != nil {
		content, _, err := readHostsFile(options.HostsPath)
		if err != nil {
			return result, err
		}
		parsed, err := splitManagedHosts(content, options.InstallationID)
		if err != nil {
			return result, err
		}
		if err := recoverPendingHosts(store, content, parsed); err != nil {
			return result, err
		}
	}
	if options.Generation < receiptGeneration(store.state) {
		return result, staleGenerationProblem("uninstall")
	}

	for len(store.state.Listeners) > 0 {
		listenerID := store.state.Listeners[0]
		if options.CloseListener == nil {
			return result, errors.New("listener cleanup is unavailable")
		}
		if err := options.CloseListener(ctx, listenerID); err != nil {
			return result, fmt.Errorf("close receipt-verified listener %s: %w", listenerID, err)
		}
		result.Removed = append(result.Removed, "listener "+listenerID)
		store.state.Listeners = store.state.Listeners[1:]
		if err := store.save(); err != nil {
			return result, err
		}
	}

	if store.state.Loopback != nil {
		if options.RemoveAliases == nil {
			return result, errors.New("loopback alias cleanup is unavailable")
		}
		aliases := append([]string(nil), store.state.Loopback.Addresses...)
		if err := options.RemoveAliases(ctx, aliases); err != nil {
			return result, fmt.Errorf("remove receipt-verified loopback aliases: %w", err)
		}
		result.Removed = append(result.Removed, "loopback aliases")
		store.state.Loopback = nil
		if err := store.save(); err != nil {
			return result, err
		}
	}

	if store.state.Hosts != nil {
		removed, conflict, err := uninstallHosts(options.HostsPath, options.InstallationID, store.state.Hosts)
		if err != nil {
			return result, err
		}
		if conflict != nil {
			result.Conflicts = append(result.Conflicts, *conflict)
		} else {
			if removed {
				result.Removed = append(result.Removed, "hosts block")
			}
			store.state.Hosts = nil
			if err := store.save(); err != nil {
				return result, err
			}
		}
	}

	if options.InstallMode == InstallModeRelease {
		store.state.ServiceArtifacts = nil
		if err := store.save(); err != nil {
			return result, err
		}
	} else {
		remainingArtifacts := make([]artifactReceipt, 0, len(store.state.ServiceArtifacts))
		for _, artifact := range store.state.ServiceArtifacts {
			removed, conflict, err := uninstallServiceArtifact(artifact)
			if err != nil {
				return result, err
			}
			if conflict != nil {
				result.Conflicts = append(result.Conflicts, *conflict)
				remainingArtifacts = append(remainingArtifacts, artifact)
				continue
			}
			if removed {
				result.Removed = append(result.Removed, artifact.Path)
			}
		}
		if len(remainingArtifacts) != len(store.state.ServiceArtifacts) {
			store.state.ServiceArtifacts = remainingArtifacts
			if err := store.save(); err != nil {
				return result, err
			}
		}
	}

	if len(result.Conflicts) != 0 {
		result.Status = UninstallStatusResidual
		return result, nil
	}
	if err := removeEnrollmentReceipt(options.EnrollmentReceiptPath, options.InstallationID, options.AuthorizedUID, options.LoopbackCIDR); err != nil {
		return result, err
	}
	if options.BeforeReceiptRemoval != nil {
		options.BeforeReceiptRemoval()
	}
	if err := os.Remove(options.ReceiptPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, fmt.Errorf("remove final helper receipt: %w", err)
	}
	if err := syncDirectory(filepath.Dir(options.ReceiptPath)); err != nil {
		return result, err
	}
	result.ReceiptRemoved = true
	result.Removed = append(result.Removed, "host-helper receipt")
	return result, nil
}

func validateUninstallOptions(options UninstallOptions) error {
	for name, path := range map[string]string{"receipt": options.ReceiptPath, "enrollment receipt": options.EnrollmentReceiptPath, "hosts": options.HostsPath} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("host-helper uninstall %s path must be clean and absolute", name)
		}
	}
	if !installationIDPattern.MatchString(options.InstallationID) || options.AuthorizedUID < 0 || !options.LoopbackCIDR.IsValid() || options.Generation < 0 {
		return errors.New("host-helper uninstall identity and generation are invalid")
	}
	return nil
}

func receiptGeneration(state receiptState) int64 {
	var generation int64
	if state.Hosts != nil && state.Hosts.Generation > generation {
		generation = state.Hosts.Generation
	}
	if state.Loopback != nil && state.Loopback.Generation > generation {
		generation = state.Loopback.Generation
	}
	return generation
}

func uninstallHosts(path, installationID string, receipt *hostsReceipt) (bool, *UninstallConflict, error) {
	original, metadata, err := readHostsFile(path)
	if err != nil {
		return false, nil, err
	}
	parsed, err := splitManagedHosts(original, installationID)
	if err != nil {
		return false, &UninstallConflict{Resource: path, Message: "The Codock hosts block is modified, duplicated, malformed, or missing.", Remediation: "Review the block for this installation and remove it manually."}, nil
	}
	if !parsed.found {
		return false, nil, nil
	}
	if digestBytes(parsed.block) != receipt.BlockDigest {
		return false, &UninstallConflict{Resource: path, Message: "The Codock hosts block is modified, duplicated, malformed, or missing.", Remediation: "Review the block for this installation and remove it manually."}, nil
	}
	replacement := append(append([]byte(nil), parsed.before...), parsed.after...)
	if bytes.Equal(original, replacement) {
		return false, nil, nil
	}
	if err := replaceHostsFile(path, original, replacement, metadata); err != nil {
		return false, nil, err
	}
	return true, nil, nil
}

func uninstallServiceArtifact(receipt artifactReceipt) (bool, *UninstallConflict, error) {
	info, err := os.Lstat(receipt.Path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false, artifactConflict(receipt.Path), nil
	}
	contents, err := os.ReadFile(receipt.Path)
	if err != nil {
		return false, nil, err
	}
	if digestBytes(contents) != receipt.ContentDigest {
		return false, artifactConflict(receipt.Path), nil
	}
	current, err := os.Lstat(receipt.Path)
	if err != nil || !os.SameFile(info, current) {
		return false, artifactConflict(receipt.Path), nil
	}
	if err := os.Remove(receipt.Path); err != nil {
		return false, nil, err
	}
	return true, nil, nil
}

func artifactConflict(path string) *UninstallConflict {
	return &UninstallConflict{Resource: path, Message: "The receipt-verified service artifact was modified or replaced.", Remediation: "Review the artifact and remove it manually if it still belongs to Codock."}
}

func uninstallEnrollmentOnly(options UninstallOptions, result UninstallResult) (UninstallResult, error) {
	if err := removeEnrollmentReceipt(options.EnrollmentReceiptPath, options.InstallationID, options.AuthorizedUID, options.LoopbackCIDR); err != nil {
		return result, err
	}
	result.ReceiptRemoved = true
	return result, nil
}

func removeEnrollmentReceipt(path, installationID string, authorizedUID int, loopbackCIDR netip.Prefix) error {
	receipt, err := ReadEnrollmentReceipt(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("verify enrollment receipt before uninstall: %w", err)
	}
	if receipt.InstallationID != installationID || receipt.AuthorizedUID != authorizedUID || receipt.LoopbackCIDR != loopbackCIDR.String() {
		return errors.New("enrollment receipt does not match the requested uninstall")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}
