package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/alereyleyva/codock/internal/manifest"
)

func runEndpoint(ctx context.Context, args []string, stdout, stderr io.Writer, client DaemonClient) int {
	command, err := ParseEndpointCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock endpoint <name> [--env <name>] [--format address|url|json|env]")
		return 2
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Codock could not determine the current directory.")
		return 2
	}
	discovery, err := manifest.Discover(workingDirectory)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Codock could not find a valid nearest-ancestor codock.yaml.")
		return 2
	}
	loaded, err := manifest.Load(discovery.ManifestPath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Codock could not load the project manifest.")
		return 2
	}
	listed, err := client.ListEnvironments(ctx, loaded.Project, command.Environment)
	if err != nil {
		return renderCommandError(stderr, err)
	}
	selected := ""
	for _, environment := range listed.Environments {
		if environment.Project == loaded.Project && environment.Environment == command.Environment {
			if selected != "" {
				_, _ = fmt.Fprintln(stderr, "The project and environment selection is ambiguous.")
				return 1
			}
			selected = environment.ID
		}
	}
	if selected == "" {
		_, _ = fmt.Fprintf(stderr, "Environment %s/%s is not tracked.\n", loaded.Project, command.Environment)
		return 1
	}
	endpoint, err := client.Endpoint(ctx, selected, command.Name)
	if err != nil {
		return renderCommandError(stderr, err)
	}
	if endpoint.Problem != nil || endpoint.Status == "unavailable" {
		renderProblemHuman(stderr, endpoint.Problem)
		return 1
	}
	if err := renderEndpoint(stdout, endpoint, command.Format); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}
	return 0
}
