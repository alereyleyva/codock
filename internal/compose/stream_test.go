package compose

import (
	"context"
	"io"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestStreamWritesPayloadOncePerReader(t *testing.T) {
	payload := []byte("services:\n  web: {}\n")
	_, err := withStreams(context.Background(), map[string][]byte{"compose.yaml": payload}, func(_ string, paths map[string]string) (CommandResult, error) {
		reader, err := os.Open(paths["compose.yaml"])
		if err != nil {
			return CommandResult{}, err
		}
		defer reader.Close()
		got := make([]byte, len(payload))
		if _, err := io.ReadFull(reader, got); err != nil {
			return CommandResult{}, err
		}
		time.Sleep(10 * time.Millisecond)
		if err := syscall.SetNonblock(int(reader.Fd()), true); err != nil {
			return CommandResult{}, err
		}
		extra := make([]byte, len(payload))
		if count, _ := reader.Read(extra); count != 0 {
			t.Fatalf("stream appended %d bytes for one reader", count)
		}
		return CommandResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
