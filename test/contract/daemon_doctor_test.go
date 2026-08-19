package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/diagnostics"
)

func TestDaemonDoctorContractReturnsOrderedSafeChecks(t *testing.T) {
	runner := diagnostics.NewRunner(
		diagnostics.CheckFunc("platform", func(context.Context) diagnostics.Result {
			return diagnostics.OK("platform", "darwin", "Supported release target")
		}),
		diagnostics.CheckFunc("vpn_conflict", func(context.Context) diagnostics.Result {
			return diagnostics.Warning("vpn_conflict", "utun4", "A VPN may overlap local routes", "Disconnect the VPN to verify the cause", diagnostics.ConfidenceSuspected)
		}),
		diagnostics.CheckFunc("http_port", func(context.Context) diagnostics.Result {
			return diagnostics.Failed("http_port", "127.0.0.1:80", "HTTP endpoints cannot be advertised", "The address is already in use", "Stop the conflicting listener, then run codock doctor again")
		}),
	)
	request := httptest.NewRequest(http.MethodPost, "/v1/doctor", strings.NewReader("{}"))
	response := httptest.NewRecorder()
	daemon.NewDoctorHandler(runner).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var got daemon.DoctorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != daemon.DiagnosticStatusFailed || len(got.Checks) != 3 {
		t.Fatalf("response = %+v", got)
	}
	if got.Checks[0].Name != "platform" || got.Checks[1].Name != "vpn_conflict" || got.Checks[2].Name != "http_port" {
		t.Fatalf("check order = %+v", got.Checks)
	}
	if got.Checks[1].Confidence != string(diagnostics.ConfidenceSuspected) || got.Checks[2].Impact == "" || got.Checks[2].Remediation == "" {
		t.Fatalf("diagnostic fields = %+v", got.Checks)
	}
	if strings.Contains(response.Body.String(), "secret-token") || strings.Contains(response.Body.String(), "upstream_host") {
		t.Fatalf("unsafe doctor response: %s", response.Body.String())
	}
}

func TestDaemonDoctorRejectsUnknownRequestFields(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/v1/doctor", strings.NewReader(`{"secret":"secret-token"}`))
	response := httptest.NewRecorder()
	daemon.NewDoctorHandler(diagnostics.NewRunner()).ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), "secret-token") {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}
