package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/alereyleyva/codock/internal/daemon"
)

type doctorClient interface {
	Doctor(context.Context) (daemon.DoctorResponse, error)
}

func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer, client doctorClient) int {
	command, err := ParseDoctorCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock doctor [--json]")
		return 2
	}
	if client == nil {
		_, _ = fmt.Fprintln(stderr, "codock doctor is unavailable because the daemon client is not configured.")
		return 1
	}
	report, err := client.Doctor(ctx)
	if err != nil {
		return renderCommandError(stderr, err)
	}
	if command.JSON {
		if err := renderDoctorJSON(stdout, report); err != nil {
			_, _ = fmt.Fprintln(stderr, "Codock could not encode the diagnostic result.")
			return 1
		}
	} else {
		renderDoctorHuman(stdout, report)
	}
	if report.Status == daemon.DiagnosticStatusFailed {
		return 1
	}
	return 0
}
