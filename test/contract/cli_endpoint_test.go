package contract_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestCLIEndpointFormatsGoldenOutput(t *testing.T) {
	root := endpointProject(t)
	t.Chdir(root)
	client := &queryClientStub{
		environments: daemon.EnvironmentListResponse{Environments: []daemon.EnvironmentResponse{{ID: "environment-feature", Project: "payments", Environment: "feature-auth"}}},
		endpoints: map[string]daemon.EndpointResponse{
			"db":  {Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable, Host: "db.feature-auth.payments.dev.test", Port: 5432, Scheme: "postgresql"},
			"web": {Name: "web", Service: "frontend", Kind: domain.EndpointKindHTTP, Status: domain.EndpointStatusAvailable, Host: "feature-auth.payments.dev.test", Port: 80, Scheme: "http"},
		},
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "address", args: []string{"endpoint", "db", "--env", "feature-auth"}, want: "db.feature-auth.payments.dev.test:5432\n"},
		{name: "URL", args: []string{"endpoint", "db", "--env", "feature-auth", "--format", "url"}, want: "postgresql://db.feature-auth.payments.dev.test:5432\n"},
		{name: "JSON", args: []string{"endpoint", "db", "--env", "feature-auth", "--format", "json"}, want: `{"name":"db","service":"postgres","kind":"tcp","status":"available","host":"db.feature-auth.payments.dev.test","port":5432,"scheme":"postgresql"}` + "\n"},
		{name: "environment", args: []string{"endpoint", "db", "--env", "feature-auth", "--format", "env"}, want: "CODOCK_DB_HOST=db.feature-auth.payments.dev.test\nCODOCK_DB_PORT=5432\nCODOCK_DB_URL=postgresql://db.feature-auth.payments.dev.test:5432\n"},
		{name: "HTTP address includes port 80", args: []string{"endpoint", "web", "--env", "feature-auth"}, want: "feature-auth.payments.dev.test:80\n"},
		{name: "HTTP URL omits port 80", args: []string{"endpoint", "web", "--env", "feature-auth", "--format", "url"}, want: "http://feature-auth.payments.dev.test\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := cli.RunWithClient(context.Background(), test.args, &stdout, &stderr, client); code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			if stdout.String() != test.want || stderr.Len() != 0 {
				t.Fatalf("stdout = %q, want %q; stderr = %q", stdout.String(), test.want, stderr.String())
			}
			if client.project != "payments" || client.environment != "feature-auth" || client.environmentID != "environment-feature" {
				t.Fatalf("selection = project %q environment %q id %q", client.project, client.environment, client.environmentID)
			}
		})
	}
}

func TestCLIEndpointMissingSchemeAndCredentialOmission(t *testing.T) {
	root := endpointProject(t)
	t.Chdir(root)
	client := &queryClientStub{
		environments: daemon.EnvironmentListResponse{Environments: []daemon.EnvironmentResponse{{ID: "environment-main", Project: "payments", Environment: "main"}}},
		endpoints: map[string]daemon.EndpointResponse{
			"metrics": {Name: "metrics", Service: "metrics", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable, Host: "metrics.payments.dev.test", Port: 9000},
			"db":      {Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable, Host: "db.payments.dev.test", Port: 5432, Scheme: "postgresql://alice:credential-canary@"},
		},
	}

	var stdout, stderr bytes.Buffer
	if code := cli.RunWithClient(context.Background(), []string{"endpoint", "metrics", "--format", "url"}, &stdout, &stderr, client); code != 2 {
		t.Fatalf("missing-scheme exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "--format address") || !strings.Contains(stderr.String(), "scheme") {
		t.Fatalf("missing-scheme stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := cli.RunWithClient(context.Background(), []string{"endpoint", "metrics", "--format", "env"}, &stdout, &stderr, client); code != 0 {
		t.Fatalf("scheme-less env exit = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != "CODOCK_METRICS_HOST=metrics.payments.dev.test\nCODOCK_METRICS_PORT=9000\n" {
		t.Fatalf("scheme-less env = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := cli.RunWithClient(context.Background(), []string{"endpoint", "db", "--format", "url"}, &stdout, &stderr, client); code != 2 {
		t.Fatalf("unsafe-scheme exit = %d", code)
	}
	if strings.Contains(stdout.String()+stderr.String(), "credential-canary") {
		t.Fatalf("endpoint output exposed credentials: stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

func endpointProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	manifest := "version: 1\nproject: payments\nendpoints:\n  db:\n    service: postgres\n    kind: tcp\n    target_port: 5432\n    scheme: postgresql\n"
	if err := os.WriteFile(filepath.Join(root, "codock.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}
