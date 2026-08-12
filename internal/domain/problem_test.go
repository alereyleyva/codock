package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestProblemJSONUsesPublicFields(t *testing.T) {
	problem := NewProblem(
		ErrorCodeComposeServiceMissing,
		"Endpoint \"db\" references a missing Compose service.",
		"endpoints.db.service",
		"Change endpoints.db.service to an available service.",
		map[string]any{"available_services": []string{"api", "database"}},
	)

	encoded, err := json.Marshal(problem)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	wantParts := []string{
		`"code":"compose_service_missing"`,
		`"message":"Endpoint \"db\" references a missing Compose service."`,
		`"resource":"endpoints.db.service"`,
		`"details":{"available_services":["api","database"]}`,
		`"remediation":"Change endpoints.db.service to an available service."`,
	}
	for _, want := range wantParts {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("Marshal() = %s, want part %s", encoded, want)
		}
	}
}

func TestWrapProblemDoesNotExposeCause(t *testing.T) {
	cause := errors.New("database password=hunter2")
	problem := WrapProblem(
		cause,
		ErrorCodeInternal,
		"Codock could not complete the request.",
		"environment:payments/main",
		"Retry the command. If it fails again, run codock doctor.",
		nil,
	)

	if !errors.Is(problem, cause) {
		t.Fatal("wrapped problem does not preserve the internal cause")
	}
	if strings.Contains(problem.Error(), "hunter2") {
		t.Fatalf("Error() exposed wrapped cause: %q", problem.Error())
	}
	encoded, err := json.Marshal(problem)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), "hunter2") {
		t.Fatalf("Marshal() exposed wrapped cause: %s", encoded)
	}
}

func TestProblemValidation(t *testing.T) {
	tests := []struct {
		name    string
		problem *Problem
		valid   bool
	}{
		{
			name:    "complete problem",
			problem: NewProblem(ErrorCodeEndpointConflict, "The endpoint cannot bind its stable address.", "db.payments.dev.test:5432", "Run codock doctor to identify the conflicting listener.", nil),
			valid:   true,
		},
		{
			name:    "missing code",
			problem: NewProblem("", "The request failed.", "", "Retry the request.", nil),
		},
		{
			name:    "invalid code",
			problem: NewProblem("Invalid Code", "The request failed.", "", "Retry the request.", nil),
		},
		{
			name:    "missing message",
			problem: NewProblem(ErrorCodeInternal, "", "", "Retry the request.", nil),
		},
		{
			name:    "missing remediation",
			problem: NewProblem(ErrorCodeInternal, "The request failed.", "", "", nil),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.problem.Validate()
			if test.valid && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			if !test.valid && err == nil {
				t.Fatal("Validate() error = nil, want invalid problem")
			}
		})
	}
}
