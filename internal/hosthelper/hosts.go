package hosthelper

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/alereyleyva/codock/internal/domain"
)

type hostsManager struct {
	path           string
	installationID string
	loopbackCIDR   netip.Prefix
	store          *receiptStore
}

type managedHostsContent struct {
	before []byte
	block  []byte
	after  []byte
	found  bool
}

func (manager *hostsManager) reconcile(request HostsRequest) (ReconcileResponse, error) {
	records, err := validateHostsRequest(request, manager.installationID, manager.loopbackCIDR)
	if err != nil {
		return ReconcileResponse{}, invalidArgumentProblem(err)
	}
	desiredDigest, err := digestJSON(records)
	if err != nil {
		return ReconcileResponse{}, err
	}

	original, metadata, err := readHostsFile(manager.path)
	if err != nil {
		return ReconcileResponse{}, err
	}
	parsed, err := splitManagedHosts(original, manager.installationID)
	if err != nil {
		return ReconcileResponse{}, domain.WrapProblem(err, ErrorCodeHostsMalformed, "The managed hosts markers are malformed.", manager.path, "Repair the Codock marker block before retrying.", nil)
	}
	if err := recoverPendingHosts(manager.store, original, parsed); err != nil {
		return ReconcileResponse{}, err
	}
	previous := manager.store.state.Hosts
	if previous != nil {
		if request.Generation < previous.Generation {
			return ReconcileResponse{}, staleGenerationProblem("hosts")
		}
		if request.Generation == previous.Generation && desiredDigest != previous.DesiredDigest {
			return ReconcileResponse{}, generationConflictProblem("hosts")
		}
	}
	if previous != nil {
		if !parsed.found || digestBytes(parsed.block) != previous.BlockDigest {
			return ReconcileResponse{}, domain.NewProblem(domain.ErrorCodeOwnershipConflict, "The managed hosts block no longer matches its receipt.", manager.path, "Restore or remove the modified Codock block, then run repair.", nil)
		}
	} else if parsed.found {
		return ReconcileResponse{}, domain.NewProblem(domain.ErrorCodeOwnershipConflict, "The managed hosts block has no ownership receipt.", manager.path, "Remove the unreceipted Codock block or restore its receipt before retrying.", nil)
	}
	if err := rejectExternalHostConflicts(parsed, records); err != nil {
		return ReconcileResponse{}, err
	}

	block := renderHostsBlock(manager.installationID, records)
	content := joinManagedHosts(parsed, block)
	contentDigest := digestBytes(content)
	if previous != nil && request.Generation == previous.Generation && bytes.Equal(content, original) {
		return ReconcileResponse{ReceiptID: previous.ReceiptID, Generation: previous.Generation, Changed: false, ContentDigest: contentDigest}, nil
	}
	if bytes.Equal(content, original) {
		receiptID, receiptErr := receiptIDForUpdate(previousReceiptID(previous))
		if receiptErr != nil {
			return ReconcileResponse{}, receiptErr
		}
		manager.store.state.Hosts = &hostsReceipt{ReceiptID: receiptID, Generation: request.Generation, DesiredDigest: desiredDigest, BlockDigest: digestBytes(block), ContentDigest: contentDigest, Records: records}
		if err := manager.store.save(); err != nil {
			return ReconcileResponse{}, err
		}
		return ReconcileResponse{ReceiptID: receiptID, Generation: request.Generation, Changed: false, ContentDigest: contentDigest}, nil
	}
	receiptID, err := receiptIDForUpdate(previousReceiptID(previous))
	if err != nil {
		return ReconcileResponse{}, err
	}
	next := hostsReceipt{ReceiptID: receiptID, Generation: request.Generation, DesiredDigest: desiredDigest, BlockDigest: digestBytes(block), ContentDigest: contentDigest, Records: records}
	pending := &pendingHostsReceipt{PreviousContentDigest: digestBytes(original), Next: next}
	manager.store.state.PendingHosts = pending
	if err := manager.store.save(); err != nil {
		manager.store.state.PendingHosts = nil
		return ReconcileResponse{}, err
	}
	if err := replaceHostsFile(manager.path, original, content, metadata); err != nil {
		return ReconcileResponse{}, err
	}
	manager.store.state.Hosts = &next
	manager.store.state.PendingHosts = nil
	if err := manager.store.save(); err != nil {
		manager.store.state.Hosts = previous
		manager.store.state.PendingHosts = pending
		return ReconcileResponse{}, err
	}
	return ReconcileResponse{ReceiptID: receiptID, Generation: request.Generation, Changed: true, ContentDigest: contentDigest}, nil
}

func recoverPendingHosts(store *receiptStore, content []byte, parsed managedHostsContent) error {
	pending := store.state.PendingHosts
	if pending == nil {
		return nil
	}
	contentDigest := digestBytes(content)
	switch contentDigest {
	case pending.PreviousContentDigest:
		store.state.PendingHosts = nil
		return store.save()
	case pending.Next.ContentDigest:
		if !parsed.found || digestBytes(parsed.block) != pending.Next.BlockDigest {
			return domain.NewProblem(domain.ErrorCodeOwnershipConflict, "The pending Codock hosts replacement does not match its receipt.", "hosts", "Review the Codock hosts block and receipt before retrying.", nil)
		}
		store.state.Hosts = &pending.Next
		store.state.PendingHosts = nil
		return store.save()
	default:
		return domain.NewProblem(domain.ErrorCodeOwnershipConflict, "The hosts file changed during interrupted Codock recovery.", "hosts", "Review the Codock hosts block and restore either the pre-change or receipt-matched content.", nil)
	}
}

func readHostsFile(path string) ([]byte, syscall.Stat_t, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, syscall.Stat_t{}, fmt.Errorf("inspect hosts file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, syscall.Stat_t{}, errors.New("hosts path must be a regular file and not a symbolic link")
	}
	file, err := openHostsNoFollow(path)
	if err != nil {
		return nil, syscall.Stat_t{}, err
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil {
		return nil, syscall.Stat_t{}, err
	}
	if !os.SameFile(info, openedInfo) {
		return nil, syscall.Stat_t{}, errors.New("hosts file changed while opening")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, syscall.Stat_t{}, err
	}
	metadata, ok := openedInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, syscall.Stat_t{}, errors.New("hosts metadata is unavailable")
	}
	return data, *metadata, nil
}

func splitManagedHosts(content []byte, installationID string) (managedHostsContent, error) {
	begin := []byte("# BEGIN CODOCK " + installationID)
	end := []byte("# END CODOCK " + installationID)
	beginIndex := markerLineIndex(content, begin)
	endIndex := markerLineIndex(content, end)
	markerMentions := bytes.Count(content, []byte("BEGIN CODOCK ")) + bytes.Count(content, []byte("END CODOCK "))
	if beginIndex < 0 && endIndex < 0 {
		if markerMentions != 0 {
			return managedHostsContent{}, errors.New("unexpected Codock marker")
		}
		return managedHostsContent{before: content}, nil
	}
	if beginIndex < 0 || endIndex < 0 || endIndex <= beginIndex || bytes.Count(content, begin) != 1 || bytes.Count(content, end) != 1 || markerMentions != 2 {
		return managedHostsContent{}, errors.New("unpaired or duplicate Codock marker")
	}
	blockEnd := endIndex + len(end)
	if blockEnd < len(content) && content[blockEnd] == '\r' {
		blockEnd++
	}
	if blockEnd < len(content) && content[blockEnd] == '\n' {
		blockEnd++
	}
	return managedHostsContent{before: content[:beginIndex], block: content[beginIndex:blockEnd], after: content[blockEnd:], found: true}, nil
}

func markerLineIndex(content, marker []byte) int {
	for offset := 0; offset <= len(content)-len(marker); {
		index := bytes.Index(content[offset:], marker)
		if index < 0 {
			return -1
		}
		index += offset
		lineStart := index == 0 || content[index-1] == '\n'
		lineEndIndex := index + len(marker)
		lineEnd := lineEndIndex == len(content) || content[lineEndIndex] == '\n' || content[lineEndIndex] == '\r'
		if lineStart && lineEnd {
			return index
		}
		offset = index + len(marker)
	}
	return -1
}

func rejectExternalHostConflicts(content managedHostsContent, records []HostRecord) error {
	desired := make(map[string]struct{}, len(records))
	for _, record := range records {
		desired[strings.ToLower(record.Hostname)] = struct{}{}
	}
	external := append(slices.Clone(content.before), content.after...)
	for _, line := range strings.Split(string(external), "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, hostname := range fields[1:] {
			if _, conflict := desired[strings.ToLower(hostname)]; conflict {
				return domain.NewProblem(ErrorCodeHostsExternalConflict, hostname+" already has a non-Codock hosts entry.", hostname, "Remove or change the external mapping, then retry.", nil)
			}
		}
	}
	return nil
}

func renderHostsBlock(installationID string, records []HostRecord) []byte {
	records = slices.Clone(records)
	sort.Slice(records, func(left, right int) bool {
		if records[left].Address == records[right].Address {
			return records[left].Hostname < records[right].Hostname
		}
		return records[left].Address < records[right].Address
	})
	var content strings.Builder
	content.WriteString("# BEGIN CODOCK ")
	content.WriteString(installationID)
	content.WriteByte('\n')
	for _, record := range records {
		content.WriteString(record.Address)
		content.WriteByte('\t')
		content.WriteString(record.Hostname)
		content.WriteByte('\n')
	}
	content.WriteString("# END CODOCK ")
	content.WriteString(installationID)
	content.WriteByte('\n')
	return []byte(content.String())
}

func joinManagedHosts(content managedHostsContent, block []byte) []byte {
	if content.found {
		result := make([]byte, 0, len(content.before)+len(block)+len(content.after))
		result = append(result, content.before...)
		result = append(result, block...)
		result = append(result, content.after...)
		return result
	}
	result := slices.Clone(content.before)
	if len(result) > 0 && result[len(result)-1] != '\n' {
		result = append(result, '\n')
	}
	return append(result, block...)
}

func replaceHostsFile(path string, original, replacement []byte, _ syscall.Stat_t) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".codock-hosts-")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Remove(temporaryPath); err != nil {
		return err
	}
	if err := cloneHostsFile(path, temporaryPath); err != nil {
		return err
	}
	temporary, err = openHostsReplacementNoFollow(temporaryPath)
	if err != nil {
		return err
	}
	if _, err := temporary.Write(replacement); err != nil {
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
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, original) {
		return errors.New("hosts file changed during reconciliation")
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return syncDirectory(directory)
}

func openHostsReplacementNoFollow(path string) (*os.File, error) {
	descriptor, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_TRUNC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("open hosts replacement without following links: %w", err)
	}
	return os.NewFile(uintptr(descriptor), path), nil
}

func receiptIDForUpdate(previousID string) (string, error) {
	if previousID != "" {
		return previousID, nil
	}
	return newReceiptID()
}

func previousReceiptID(previous *hostsReceipt) string {
	if previous == nil {
		return ""
	}
	return previous.ReceiptID
}
