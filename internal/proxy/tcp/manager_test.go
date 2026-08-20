package tcp

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestManagerReportsUpstreamDialFailure(t *testing.T) {
	errors := make(chan error, 1)
	manager := NewManager(func(_ string, err error) { errors <- err })
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Add(context.Background(), "db", listener, "127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	select {
	case reported := <-errors:
		if !strings.Contains(reported.Error(), "dial TCP upstream") {
			t.Fatalf("reported error = %v", reported)
		}
	case <-time.After(time.Second):
		t.Fatal("upstream dial failure was not reported")
	}
}
