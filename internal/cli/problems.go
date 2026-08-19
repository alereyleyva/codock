package cli

import (
	"fmt"
	"io"

	"github.com/alereyleyva/codock/internal/domain"
)

func renderProblemHuman(writer io.Writer, problem *domain.Problem) {
	if problem == nil {
		return
	}
	if problem.Resource != "" {
		_, _ = fmt.Fprintf(writer, "Problem [%s]: %s\n", problem.Resource, problem.Message)
	} else {
		_, _ = fmt.Fprintf(writer, "Problem: %s\n", problem.Message)
	}
	if problem.Remediation != "" {
		_, _ = fmt.Fprintf(writer, "Next: %s\n", problem.Remediation)
	}
}
