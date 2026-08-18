package contract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestCLIListEnvironmentsHumanAndJSONGoldenOutput(t *testing.T) {
	client := &queryClientStub{environments: daemon.EnvironmentListResponse{Environments: []daemon.EnvironmentResponse{
		{
			ID: "environment-feature", Project: "payments", Environment: "feature-auth", ComposeProjectName: "payments-feature-auth", Status: domain.EnvironmentStatusDegraded,
			Services: []daemon.ServiceResponse{{Name: "postgres", Status: domain.ServiceStatusRunning, Endpoints: []daemon.EndpointResponse{{Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusUnavailable, Host: "db.feature-auth.payments.dev.test", Port: 5432, Scheme: "postgresql"}}}},
		},
		{
			ID: "environment-main", Project: "payments", Environment: "main", ComposeProjectName: "payments", Status: domain.EnvironmentStatusReady,
			Services: []daemon.ServiceResponse{
				{Name: "postgres", Status: domain.ServiceStatusRunning, Endpoints: []daemon.EndpointResponse{{Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable, Host: "db.payments.dev.test", Port: 5432, Scheme: "postgresql"}}},
				{Name: "frontend", Status: domain.ServiceStatusRunning, Endpoints: []daemon.EndpointResponse{{Name: "web", Service: "frontend", Kind: domain.EndpointKindHTTP, Status: domain.EndpointStatusAvailable, Host: "payments.dev.test", Port: 80, Scheme: "http"}}},
			},
		},
	}}}

	var stdout, stderr bytes.Buffer
	if code := cli.RunWithClient(context.Background(), []string{"ps"}, &stdout, &stderr, client); code != 0 {
		t.Fatalf("human exit = %d, stderr = %q", code, stderr.String())
	}
	wantHuman := "PROJECT   ENVIRONMENT   SERVICE   STATUS       ENDPOINT\n" +
		"payments  feature-auth  postgres  unavailable  db.feature-auth.payments.dev.test:5432\n" +
		"payments  main          frontend  available    http://payments.dev.test\n" +
		"payments  main          postgres  available    db.payments.dev.test:5432\n"
	if stdout.String() != wantHuman || stderr.Len() != 0 {
		t.Fatalf("human stdout = %q, want %q; stderr = %q", stdout.String(), wantHuman, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := cli.RunWithClient(context.Background(), []string{"ps", "--project", "payments", "--env", "main", "--json"}, &stdout, &stderr, client); code != 0 {
		t.Fatalf("JSON exit = %d, stderr = %q", code, stderr.String())
	}
	wantJSON := `{"environments":[{"project":"payments","environment":"main","compose_project_name":"payments","status":"ready","services":[{"name":"frontend","status":"running","endpoints":[{"name":"web","kind":"http","status":"available","host":"payments.dev.test","port":80,"scheme":"http"}]},{"name":"postgres","status":"running","endpoints":[{"name":"db","kind":"tcp","status":"available","host":"db.payments.dev.test","port":5432,"scheme":"postgresql"}]}]}]}` + "\n"
	if stdout.String() != wantJSON || stderr.Len() != 0 {
		t.Fatalf("JSON stdout = %q, want %q; stderr = %q", stdout.String(), wantJSON, stderr.String())
	}
	if client.project != "payments" || client.environment != "main" {
		t.Fatalf("filters = %q/%q, want exact payments/main", client.project, client.environment)
	}
	var parsed any
	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	if err := decoder.Decode(&parsed); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if err := decoder.Decode(&parsed); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout contains more than one JSON value: %v", err)
	}
	if strings.Contains(stdout.String(), "environment-main") {
		t.Fatalf("CLI JSON exposed daemon selection ID: %s", stdout.String())
	}
}

func TestCLIListEnvironmentsExitCodesAndStreams(t *testing.T) {
	tests := []struct {
		name string
		args []string
		fail error
		want int
	}{
		{name: "invalid project", args: []string{"ps", "--project", "Payments"}, want: 2},
		{name: "invalid environment", args: []string{"ps", "--env", "feature/auth"}, want: 2},
		{name: "daemon failure", args: []string{"ps", "--json"}, fail: errors.New("unavailable"), want: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &queryClientStub{listErr: test.fail}
			var stdout, stderr bytes.Buffer
			if code := cli.RunWithClient(context.Background(), test.args, &stdout, &stderr, client); code != test.want {
				t.Fatalf("exit = %d, want %d", code, test.want)
			}
			if stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
		})
	}
}

type queryClientStub struct {
	environments  daemon.EnvironmentListResponse
	endpoints     map[string]daemon.EndpointResponse
	listErr       error
	endpointErr   error
	project       string
	environment   string
	environmentID string
	endpointName  string
}

func (*queryClientStub) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, errors.New("unexpected up request")
}

func (*queryClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{}, errors.New("unexpected operation request")
}

func (client *queryClientStub) ListEnvironments(_ context.Context, project, environment string) (daemon.EnvironmentListResponse, error) {
	client.project = project
	client.environment = environment
	return client.environments, client.listErr
}

func (client *queryClientStub) Endpoint(_ context.Context, environmentID, endpointName string) (daemon.EndpointResponse, error) {
	client.environmentID = environmentID
	client.endpointName = endpointName
	return client.endpoints[endpointName], client.endpointErr
}
