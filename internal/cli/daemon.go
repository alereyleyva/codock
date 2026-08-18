package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/logging"
)

type daemonRunner func(context.Context, app.DaemonOptions) error

func run(ctx context.Context, args []string, stderr io.Writer, runDaemon daemonRunner) int {
	if len(args) != 2 || args[0] != "daemon" || args[1] != "run" {
		_, _ = fmt.Fprintln(stderr, "Usage: codock daemon run")
		return 2
	}
	if err := runDaemon(ctx, app.DaemonOptions{}); err != nil {
		_, _ = fmt.Fprintf(stderr, "codock daemon could not start: %s\n", logging.Redact(err.Error()))
		_, _ = fmt.Fprintln(stderr, "Check private path permissions and whether another daemon is already running, then retry.")
		return 1
	}
	return 0
}
