package manifest

import (
	"fmt"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
)

func validationProblem(message, resource, remediation string) error {
	return domain.NewProblem(domain.ErrorCodeInvalidArgument, message, resource, remediation, nil)
}

func decodeProblem(err error) error {
	message := err.Error()
	resource := "manifest"
	remediation := "Correct the YAML field and retry."
	if strings.Contains(message, "field ") && strings.Contains(message, "not found") {
		field := strings.SplitN(message, "field ", 2)[1]
		field = strings.SplitN(field, " ", 2)[0]
		if field != "" {
			resource = field
		}
		remediation = "Remove the unknown field or replace it with a field defined by the codock-v1 schema."
	}
	return domain.WrapProblem(err, domain.ErrorCodeInvalidArgument, "The manifest cannot be decoded.", resource, remediation, nil)
}

func structureProblem(err error) error {
	message := err.Error()
	resource := "manifest"
	remediation := "Correct the YAML structure and retry."
	if marker := " contains duplicate key "; strings.Contains(message, marker) {
		resource = strings.SplitN(message, marker, 2)[0]
		remediation = "Keep one value for this field; endpoint and field names must be unique."
	}
	return domain.WrapProblem(err, domain.ErrorCodeInvalidArgument, "The manifest YAML structure is invalid.", resource, remediation, nil)
}

func endpointField(name, field string) string {
	return fmt.Sprintf("endpoints.%s.%s", name, field)
}
