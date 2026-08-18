package cli

import (
	"context"
	"io"
	"os"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/manifest"
)

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "up" {
		client, err := daemon.Dial(ctx, daemon.ClientOptions{BuildInfo: app.CurrentBuildInfo()})
		if err != nil {
			return renderCommandError(stderr, err)
		}
		defer client.Close()
		return runUp(ctx, args[1:], stdout, stderr, upDependencies{
			discover:         manifest.Discover,
			client:           client,
			requestID:        newRequestID,
			workingDirectory: func() (string, error) { return os.Getwd() },
		})
	}
	return run(ctx, args, stderr, app.RunDaemon)
}
