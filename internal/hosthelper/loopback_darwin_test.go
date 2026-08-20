package hosthelper

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestDarwinLoopbackReplacesNonHostAlias(t *testing.T) {
	runner := &darwinLoopbackRunner{inspection: "lo0: flags=8049\n\tinet 127.0.0.1 netmask 0xff000000\n\tinet 127.80.20.14 netmask 0xff000000\n"}
	adapter := &darwinLoopbackAdapter{runner: runner}
	changed, err := adapter.Reconcile(context.Background(), []string{"127.80.20.14"}, []string{"127.80.20.14"})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("non-/32 alias was left unchanged")
	}
	want := []string{
		"/sbin/ifconfig lo0",
		"/sbin/ifconfig lo0 inet 127.80.20.14 -alias",
		"/sbin/ifconfig lo0 inet 127.80.20.14 netmask 255.255.255.255 alias",
	}
	if !slices.Equal(runner.calls, want) {
		t.Fatalf("calls = %v, want %v", runner.calls, want)
	}
}

type darwinLoopbackRunner struct {
	inspection string
	calls      []string
}

func (runner *darwinLoopbackRunner) Run(_ context.Context, name string, arguments ...string) ([]byte, error) {
	runner.calls = append(runner.calls, strings.Join(append([]string{name}, arguments...), " "))
	if len(arguments) == 1 {
		return []byte(runner.inspection), nil
	}
	return nil, nil
}
