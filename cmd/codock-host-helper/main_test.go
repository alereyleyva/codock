package main

import (
	"bytes"
	"context"
	"testing"
)

func TestRunDispatchesOnlyEnrollAndServe(t *testing.T) {
	tests := []struct {
		arguments []string
		wantCall  string
		wantCode  int
	}{
		{arguments: []string{"enroll", "--installation", "i", "--uid", "1", "--loopback-cidr", "127.80.0.0/16"}, wantCall: "enroll", wantCode: 0},
		{arguments: []string{"serve"}, wantCall: "serve", wantCode: 0},
		{arguments: []string{"serve", "extra"}, wantCode: 2},
		{arguments: []string{"unknown"}, wantCode: 2},
	}
	for _, test := range tests {
		calls := []string{}
		options := commandOptions{
			enroll: func([]string) error { calls = append(calls, "enroll"); return nil },
			serve:  func(context.Context) error { calls = append(calls, "serve"); return nil },
		}
		code := run(context.Background(), test.arguments, &bytes.Buffer{}, &bytes.Buffer{}, options)
		if code != test.wantCode {
			t.Fatalf("run(%v) = %d, want %d", test.arguments, code, test.wantCode)
		}
		if test.wantCall == "" && len(calls) != 0 || test.wantCall != "" && (len(calls) != 1 || calls[0] != test.wantCall) {
			t.Fatalf("run(%v) calls = %v", test.arguments, calls)
		}
	}
}

func TestBuildMetadataDefaultsAreDeterministic(t *testing.T) {
	if version != "dev" || commit != "unknown" || buildDate != "unknown" || installMode != "source-development" {
		t.Fatalf("build metadata = version:%q commit:%q date:%q mode:%q", version, commit, buildDate, installMode)
	}
}
