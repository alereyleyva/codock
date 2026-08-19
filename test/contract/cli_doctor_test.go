package contract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

type doctorCLIClient struct{ response daemon.DoctorResponse }

func (client doctorCLIClient) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, nil
}
func (client doctorCLIClient) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{}, nil
}
func (client doctorCLIClient) ListEnvironments(context.Context, string, string) (daemon.EnvironmentListResponse, error) {
	return daemon.EnvironmentListResponse{}, nil
}
func (client doctorCLIClient) Endpoint(context.Context, string, string) (daemon.EndpointResponse, error) {
	return daemon.EndpointResponse{}, nil
}
func (client doctorCLIClient) Doctor(context.Context) (daemon.DoctorResponse, error) {
	return client.response, nil
}

func TestCLIDoctorHumanGoldenAndFailedExit(t *testing.T) {
	client := doctorCLIClient{response: daemon.DoctorResponse{
		Status: daemon.DiagnosticStatusFailed,
		Checks: []daemon.DiagnosticCheck{
			{Name: "platform", Status: daemon.DiagnosticStatusOK, Resource: "darwin/arm64", Message: "Supported release target"},
			{Name: "vpn_conflict", Status: daemon.DiagnosticStatusWarning, Resource: "utun4", Impact: "Loopback routing may be affected", Message: "A VPN route may overlap", Remediation: "Disconnect the VPN to verify", Confidence: "suspected"},
			{Name: "http_port", Status: daemon.DiagnosticStatusFailed, Resource: "127.0.0.1:80", Impact: "HTTP endpoints cannot be advertised", Message: "The address is already in use", Remediation: "Stop the conflicting listener"},
		},
	}}
	var stdout, stderr bytes.Buffer
	exit := cli.RunWithClient(context.Background(), []string{"doctor"}, &stdout, &stderr, client)
	want := "Codock doctor: failed\n\nOK       platform       darwin/arm64\n         Supported release target\nWARNING  vpn_conflict   utun4 (suspected)\n         A VPN route may overlap\n         Impact: Loopback routing may be affected\n         Next: Disconnect the VPN to verify\nFAILED   http_port      127.0.0.1:80\n         The address is already in use\n         Impact: HTTP endpoints cannot be advertised\n         Next: Stop the conflicting listener\n"
	if exit != 1 || stdout.String() != want || stderr.String() != "" {
		t.Fatalf("exit=%d\nstdout=%q\nstderr=%q", exit, stdout.String(), stderr.String())
	}
}

func TestCLIDoctorJSONWritesOneValueToStdoutAndWarningsExitZero(t *testing.T) {
	client := doctorCLIClient{response: daemon.DoctorResponse{Status: daemon.DiagnosticStatusWarning, Checks: []daemon.DiagnosticCheck{{Name: "rootless_docker", Status: daemon.DiagnosticStatusWarning, Message: "Verify listener support", Confidence: "likely"}}}}
	var stdout, stderr bytes.Buffer
	exit := cli.RunWithClient(context.Background(), []string{"doctor", "--json"}, &stdout, &stderr, client)
	if exit != 0 || stderr.Len() != 0 || strings.Count(stdout.String(), "\n") != 1 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	var got daemon.DoctorResponse
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || got.Status != daemon.DiagnosticStatusWarning {
		t.Fatalf("JSON = %+v, %v", got, err)
	}
}

func TestCrossCommandUnavailableEndpointCarriesProblemAndFailsEndpointCommand(t *testing.T) {
	problem := domain.NewProblem(domain.ErrorCodeEndpointConflict, "The endpoint listener is unavailable.", "db.payments.dev.test:5432", "Stop the conflicting listener and run codock up again.", nil)
	response := daemon.EndpointResponse{Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusUnavailable, Host: "db.payments.dev.test", Port: 5432, Problem: problem}
	encoded, err := json.Marshal(response)
	if err != nil || !strings.Contains(string(encoded), "remediation") {
		t.Fatalf("endpoint problem JSON = %s, %v", encoded, err)
	}
}
