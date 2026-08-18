package cli

import (
	"bytes"
	"context"
	"testing"
)

func TestEnvironmentCommandParsingDefaultsAndTargetsExactly(t *testing.T) {
	up, err := ParseUpCommand(nil)
	if err != nil || up.Environment != "main" {
		t.Fatalf("default up = %#v, %v", up, err)
	}
	up, err = ParseUpCommand([]string{"--env", "feature-auth", "--json"})
	if err != nil || up.Environment != "feature-auth" || !up.JSON {
		t.Fatalf("explicit up = %#v, %v", up, err)
	}
	down, err := ParseDownCommand([]string{"--env=feature-auth", "--project", "payments", "--volumes", "--forget", "--json"})
	if err != nil || down.Environment != "feature-auth" || down.Project != "payments" || !down.DeleteVolumes || !down.Forget || !down.JSON {
		t.Fatalf("down = %#v, %v", down, err)
	}
	endpoint, err := ParseEndpointCommand([]string{"db", "--env", "feature-auth", "--format", "json"})
	if err != nil || endpoint.Name != "db" || endpoint.Environment != "feature-auth" || endpoint.Format != "json" {
		t.Fatalf("endpoint = %#v, %v", endpoint, err)
	}
}

func TestEnvironmentCommandParsingRejectsInvalidOrAmbiguousArguments(t *testing.T) {
	for _, parse := range []func() error{
		func() error { _, err := ParseUpCommand([]string{"--env", "Feature/Auth"}); return err },
		func() error { _, err := ParseDownCommand([]string{"--env", "-bad"}); return err },
		func() error { _, err := ParseEndpointCommand([]string{"db", "--env", "main", "extra"}); return err },
		func() error { _, err := ParseEndpointCommand([]string{"db", "--format", "yaml"}); return err },
	} {
		if err := parse(); err == nil {
			t.Fatal("invalid command arguments were accepted")
		}
	}
}

func TestRunRejectsInvalidClientArgumentsBeforeDialing(t *testing.T) {
	for _, args := range [][]string{
		{"up", "--env", "Feature/Auth"},
		{"ps", "--project", "Payments"},
		{"endpoint"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(context.Background(), args, &stdout, &stderr); code != 2 {
			t.Fatalf("Run(%v) exit = %d, stdout = %q, stderr = %q", args, code, stdout.String(), stderr.String())
		}
		if stdout.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("Run(%v) stdout = %q, stderr = %q", args, stdout.String(), stderr.String())
		}
	}
}
