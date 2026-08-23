package hosthelper

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type receiptStore struct {
	path  string
	state receiptState
}

type receiptState struct {
	InstallationID   string               `json:"installation_id"`
	AuthorizedUID    int                  `json:"authorized_uid"`
	LoopbackCIDR     string               `json:"loopback_cidr"`
	Hosts            *hostsReceipt        `json:"hosts,omitempty"`
	PendingHosts     *pendingHostsReceipt `json:"pending_hosts,omitempty"`
	Loopback         *loopbackReceipt     `json:"loopback,omitempty"`
	Listeners        []string             `json:"listeners,omitempty"`
	ServiceArtifacts []artifactReceipt    `json:"service_artifacts,omitempty"`
}

type artifactReceipt struct {
	Path          string `json:"path"`
	ContentDigest string `json:"content_digest"`
}

type hostsReceipt struct {
	ReceiptID     string       `json:"receipt_id"`
	Generation    int64        `json:"generation"`
	DesiredDigest string       `json:"desired_digest"`
	BlockDigest   string       `json:"block_digest"`
	ContentDigest string       `json:"content_digest"`
	Records       []HostRecord `json:"records"`
}

type pendingHostsReceipt struct {
	PreviousContentDigest string       `json:"previous_content_digest"`
	Next                  hostsReceipt `json:"next"`
}

type loopbackReceipt struct {
	ReceiptID     string   `json:"receipt_id"`
	Generation    int64    `json:"generation"`
	DesiredDigest string   `json:"desired_digest"`
	Addresses     []string `json:"addresses"`
}

func openReceiptStore(path, installationID string, authorizedUID int, loopbackCIDR netip.Prefix) (*receiptStore, error) {
	store := &receiptStore{path: path}
	info, inspectErr := os.Lstat(path)
	if inspectErr == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o600 {
			return nil, errors.New("helper receipt path must be a regular 0600 file and not a symbolic link")
		}
		metadata, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(metadata.Uid) != os.Geteuid() {
			return nil, errors.New("helper receipt file has an unexpected owner")
		}
	} else if !errors.Is(inspectErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect helper receipts: %w", inspectErr)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		store.state = receiptState{
			InstallationID: installationID,
			AuthorizedUID:  authorizedUID,
			LoopbackCIDR:   loopbackCIDR.String(),
		}
		if err := store.save(); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read helper receipts: %w", err)
	}
	if err := decodeStrictBytes(data, &store.state); err != nil {
		return nil, fmt.Errorf("decode helper receipts: %w", err)
	}
	if store.state.InstallationID != installationID || store.state.AuthorizedUID != authorizedUID || store.state.LoopbackCIDR != loopbackCIDR.String() {
		return nil, errors.New("helper enrollment receipt does not match server configuration")
	}
	if err := validateReceiptState(store.state, loopbackCIDR); err != nil {
		return nil, fmt.Errorf("validate helper receipts: %w", err)
	}
	return store, nil
}

func validateReceiptState(state receiptState, loopbackCIDR netip.Prefix) error {
	if state.Hosts != nil {
		if err := validateHostsReceipt(state.InstallationID, state.Hosts, loopbackCIDR); err != nil {
			return err
		}
	}
	if state.PendingHosts != nil {
		if !strings.HasPrefix(state.PendingHosts.PreviousContentDigest, "sha256:") {
			return errors.New("pending hosts receipt is incomplete")
		}
		if err := validateHostsReceipt(state.InstallationID, &state.PendingHosts.Next, loopbackCIDR); err != nil {
			return fmt.Errorf("validate pending hosts receipt: %w", err)
		}
	}
	if state.Loopback != nil {
		if state.Loopback.ReceiptID == "" || state.Loopback.Generation < 0 || !strings.HasPrefix(state.Loopback.DesiredDigest, "sha256:") {
			return errors.New("loopback receipt is incomplete")
		}
		request := LoopbackRequest{InstallationID: state.InstallationID, Generation: state.Loopback.Generation, Addresses: state.Loopback.Addresses}
		addresses, err := validateLoopbackRequest(request, state.InstallationID, loopbackCIDR)
		if err != nil {
			return err
		}
		digest, err := digestJSON(addresses)
		if err != nil || digest != state.Loopback.DesiredDigest {
			return errors.New("loopback receipt digest does not match its addresses")
		}
	}
	seenListeners := make(map[string]struct{}, len(state.Listeners))
	for _, listenerID := range state.Listeners {
		if strings.TrimSpace(listenerID) == "" {
			return errors.New("listener receipt is incomplete")
		}
		if _, exists := seenListeners[listenerID]; exists {
			return errors.New("listener receipt is duplicated")
		}
		seenListeners[listenerID] = struct{}{}
	}
	seenArtifacts := make(map[string]struct{}, len(state.ServiceArtifacts))
	for _, artifact := range state.ServiceArtifacts {
		if !filepath.IsAbs(artifact.Path) || filepath.Clean(artifact.Path) != artifact.Path || !strings.HasPrefix(artifact.ContentDigest, "sha256:") {
			return errors.New("service artifact receipt is incomplete")
		}
		if _, exists := seenArtifacts[artifact.Path]; exists {
			return errors.New("service artifact receipt is duplicated")
		}
		seenArtifacts[artifact.Path] = struct{}{}
	}
	return nil
}

func validateHostsReceipt(installationID string, receipt *hostsReceipt, loopbackCIDR netip.Prefix) error {
	if receipt.ReceiptID == "" || receipt.Generation < 0 || !strings.HasPrefix(receipt.DesiredDigest, "sha256:") || !strings.HasPrefix(receipt.BlockDigest, "sha256:") || !strings.HasPrefix(receipt.ContentDigest, "sha256:") {
		return errors.New("hosts receipt is incomplete")
	}
	request := HostsRequest{InstallationID: installationID, Generation: receipt.Generation, Records: receipt.Records}
	records, err := validateHostsRequest(request, installationID, loopbackCIDR)
	if err != nil {
		return err
	}
	digest, err := digestJSON(records)
	if err != nil || digest != receipt.DesiredDigest {
		return errors.New("hosts receipt digest does not match its records")
	}
	return nil
}

func (store *receiptStore) save() error {
	data, err := json.Marshal(store.state)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	directory := filepath.Dir(store.path)
	temporary, err := os.CreateTemp(directory, ".codock-receipts-")
	if err != nil {
		return fmt.Errorf("create receipt replacement: %w", err)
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
	if err := os.Rename(temporaryPath, store.path); err != nil {
		return fmt.Errorf("replace receipt store: %w", err)
	}
	return syncDirectory(directory)
}

func decodeStrictBytes(data []byte, value any) error {
	return decodeStrict(bytes.NewReader(data), value)
}

func newReceiptID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
