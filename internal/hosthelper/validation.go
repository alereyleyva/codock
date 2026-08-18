package hosthelper

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
)

var (
	hostLabelPattern      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	listenerIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
	installationIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

func validateHostsRequest(request HostsRequest, installationID string, loopbackCIDR netip.Prefix) ([]HostRecord, error) {
	if err := validateRequestIdentity(request.InstallationID, installationID, request.Generation); err != nil {
		return nil, err
	}
	if request.Records == nil || len(request.Records) > 4096 {
		return nil, errors.New("records must be an array with at most 4096 entries")
	}
	records := slices.Clone(request.Records)
	hostnames := make(map[string]struct{}, len(records))
	listenerIDs := make(map[string]struct{}, len(records))
	for _, record := range records {
		if !validHostname(record.Hostname) {
			return nil, fmt.Errorf("hostname %q is not an exact dev.test name", record.Hostname)
		}
		address, err := parseApprovedAddress(record.Address, loopbackCIDR)
		if err != nil {
			return nil, err
		}
		if _, exists := hostnames[record.Hostname]; exists {
			return nil, fmt.Errorf("hostname %q is duplicated", record.Hostname)
		}
		hostnames[record.Hostname] = struct{}{}
		if record.ListenerID == "" {
			if address.String() != "127.0.0.1" || record.PublicPort != 0 || record.Transport != "" {
				return nil, fmt.Errorf("HTTP host record %q has listener metadata or a non-gateway address", record.Hostname)
			}
			continue
		}
		if !listenerIDPattern.MatchString(record.ListenerID) || !strings.HasPrefix(record.ListenerID, "endpoint:") || record.PublicPort < 1 || record.PublicPort > 65535 || record.Transport != TransportTCP {
			return nil, fmt.Errorf("TCP host record %q has invalid listener metadata", record.Hostname)
		}
		if _, exists := listenerIDs[record.ListenerID]; exists {
			return nil, fmt.Errorf("listener ID %q is duplicated", record.ListenerID)
		}
		listenerIDs[record.ListenerID] = struct{}{}
	}
	sort.Slice(records, func(left, right int) bool {
		if records[left].Hostname == records[right].Hostname {
			return records[left].Address < records[right].Address
		}
		return records[left].Hostname < records[right].Hostname
	})
	return records, nil
}

func validateLoopbackRequest(request LoopbackRequest, installationID string, loopbackCIDR netip.Prefix) ([]string, error) {
	if err := validateRequestIdentity(request.InstallationID, installationID, request.Generation); err != nil {
		return nil, err
	}
	if request.Addresses == nil || len(request.Addresses) > 4096 {
		return nil, errors.New("addresses must be an array with at most 4096 entries")
	}
	addresses := slices.Clone(request.Addresses)
	seen := make(map[string]struct{}, len(addresses))
	for _, rawAddress := range addresses {
		address, err := parseApprovedAddress(rawAddress, loopbackCIDR)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[address.String()]; exists {
			return nil, fmt.Errorf("loopback address %q is duplicated", rawAddress)
		}
		seen[address.String()] = struct{}{}
	}
	sort.Strings(addresses)
	return addresses, nil
}

func validateListenerRequest(request ListenerRequest, installationID string, loopbackCIDR netip.Prefix) error {
	if err := validateRequestIdentity(request.InstallationID, installationID, request.Generation); err != nil {
		return err
	}
	if !listenerIDPattern.MatchString(request.ListenerID) || request.Port < 1 || request.Port > 65535 || request.Transport != TransportTCP {
		return errors.New("listener ID, port, or transport is invalid")
	}
	if _, err := parseApprovedAddress(request.Address, loopbackCIDR); err != nil {
		return err
	}
	switch request.Purpose {
	case ListenerPurposeHTTPGateway:
		if request.ListenerID != "http-gateway" || request.Address != "127.0.0.1" || request.Port != 80 || request.Hostname != "" {
			return errors.New("HTTP gateway listener must be http-gateway on 127.0.0.1:80")
		}
	case ListenerPurposeTCPEndpoint:
		if !strings.HasPrefix(request.ListenerID, "endpoint:") || !validHostname(request.Hostname) {
			return errors.New("TCP endpoint listener ID or hostname is invalid")
		}
	default:
		return errors.New("listener purpose is invalid")
	}
	return nil
}

func validateRequestIdentity(actual, expected string, generation int64) error {
	if !installationIDPattern.MatchString(actual) || actual != expected {
		return errors.New("installation ID does not match the enrolled installation")
	}
	if generation < 0 {
		return errors.New("generation must be non-negative")
	}
	return nil
}

func parseApprovedAddress(value string, loopbackCIDR netip.Prefix) (netip.Addr, error) {
	address, err := netip.ParseAddr(value)
	if err != nil || !address.Is4() || !address.IsLoopback() || (address.String() != "127.0.0.1" && !loopbackCIDR.Contains(address)) {
		return netip.Addr{}, fmt.Errorf("address %q is outside the approved loopback range", value)
	}
	if address.String() != value {
		return netip.Addr{}, fmt.Errorf("address %q is not canonical", value)
	}
	return address, nil
}

func validHostname(hostname string) bool {
	if len(hostname) > 253 || !strings.HasSuffix(hostname, ".dev.test") {
		return false
	}
	labels := strings.Split(hostname, ".")
	if len(labels) < 3 || labels[len(labels)-2] != "dev" || labels[len(labels)-1] != "test" {
		return false
	}
	for _, label := range labels[:len(labels)-2] {
		if !hostLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func digestJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return digestBytes(data), nil
}

func digestBytes(value []byte) string {
	digest := sha256.Sum256(value)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func staleGenerationProblem(resource string) *domain.Problem {
	return domain.NewProblem(ErrorCodeStaleGeneration, "The requested host generation is older than the applied generation.", resource, "Refresh desired state and retry with a newer generation.", nil)
}

func generationConflictProblem(resource string) *domain.Problem {
	return domain.NewProblem(ErrorCodeGenerationConflict, "The requested generation already identifies different desired host state.", resource, "Allocate a new generation for the changed desired state and retry.", nil)
}

func invalidArgumentProblem(err error) *domain.Problem {
	return domain.WrapProblem(err, domain.ErrorCodeInvalidArgument, "The host-helper request is invalid.", "request_body", "Send only valid typed host-helper fields and values.", nil)
}
