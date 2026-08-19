package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/alereyleyva/codock/internal/daemon"
)

func renderDoctorJSON(writer io.Writer, report daemon.DoctorResponse) error {
	return json.NewEncoder(writer).Encode(report)
}

func renderDoctorHuman(writer io.Writer, report daemon.DoctorResponse) {
	_, _ = fmt.Fprintf(writer, "Codock doctor: %s\n", report.Status)
	if len(report.Checks) > 0 {
		_, _ = fmt.Fprintln(writer)
	}
	for _, check := range report.Checks {
		label := strings.ToUpper(string(check.Status))
		resource := check.Resource
		if check.Status == daemon.DiagnosticStatusWarning && check.Confidence != "" {
			resource += " (" + check.Confidence + ")"
		}
		_, _ = fmt.Fprintf(writer, "%-8s %-14s %s\n", label, check.Name, resource)
		_, _ = fmt.Fprintf(writer, "         %s\n", check.Message)
		if check.Impact != "" && check.Impact != check.Message {
			_, _ = fmt.Fprintf(writer, "         Impact: %s\n", check.Impact)
		}
		if check.Remediation != "" {
			_, _ = fmt.Fprintf(writer, "         Next: %s\n", check.Remediation)
		}
	}
}
