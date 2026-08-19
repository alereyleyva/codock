package daemon

import (
	"context"
	"net/http"

	"github.com/alereyleyva/codock/internal/diagnostics"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
)

type DoctorRunner interface {
	Run(context.Context) diagnostics.Report
}

type doctorRequest struct{}

func NewDoctorHandler(runner DoctorRunner) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/doctor" {
			wrongMethodHandler(response, request)
			return
		}
		var body doctorRequest
		if err := DecodeStrict(request.Body, &body); err != nil {
			writeProblem(response, http.StatusBadRequest, domain.NewProblem(domain.ErrorCodeInvalidArgument, "The doctor request is invalid.", "request_body", "Retry with a supported Codock CLI.", nil))
			return
		}
		if runner == nil {
			writeProblem(response, http.StatusServiceUnavailable, domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Diagnostics are unavailable.", "doctor", "Restart the Codock daemon and retry.", nil))
			return
		}
		writeJSON(response, http.StatusOK, mapDoctorReport(runner.Run(request.Context())))
	})
}

func mapDoctorReport(report diagnostics.Report) DoctorResponse {
	response := DoctorResponse{Status: DiagnosticStatus(report.Status), Checks: make([]DiagnosticCheck, 0, len(report.Checks))}
	for _, check := range report.Checks {
		response.Checks = append(response.Checks, DiagnosticCheck{
			Name: check.Name, Status: DiagnosticStatus(check.Status), Resource: logging.Redact(check.Resource),
			Impact: logging.Redact(check.Impact), Message: logging.Redact(check.Message),
			Remediation: logging.Redact(check.Remediation), Confidence: string(check.Confidence), DurationMS: check.DurationMS,
		})
	}
	return response
}

func (client *Client) Doctor(ctx context.Context) (DoctorResponse, error) {
	var response DoctorResponse
	if err := client.Do(ctx, http.MethodPost, "/doctor", doctorRequest{}, &response); err != nil {
		return DoctorResponse{}, err
	}
	return response, nil
}
