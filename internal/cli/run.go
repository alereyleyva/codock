package cli

import (
	"context"
	"io"

	"github.com/alereyleyva/codock/internal/app"
)

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return run(ctx, args, stderr, app.RunDaemon)
}
