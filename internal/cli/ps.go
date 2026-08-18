package cli

import (
	"context"
	"fmt"
	"io"
)

func runPS(ctx context.Context, args []string, stdout, stderr io.Writer, client DaemonClient) int {
	command, err := ParsePSCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock ps [--project <name>] [--env <name>] [--json]")
		return 2
	}
	listed, err := client.ListEnvironments(ctx, command.Project, command.Environment)
	if err != nil {
		return renderCommandError(stderr, err)
	}
	if command.JSON {
		if err := renderPSJSON(stdout, listed, command.Project, command.Environment); err != nil {
			_, _ = fmt.Fprintln(stderr, "Codock could not encode the environment list.")
			return 1
		}
	} else {
		renderPSHuman(stdout, listed, command.Project, command.Environment)
	}
	return 0
}
