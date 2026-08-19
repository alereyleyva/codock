package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
)

type downClient interface {
	SubmitDown(context.Context, daemon.DownRequest) (daemon.OperationAcceptedResponse, error)
	Operation(context.Context, string) (daemon.OperationResponse, error)
}

type downDependencies struct {
	discover         func(string) (manifest.Discovery, error)
	client           downClient
	requestID        func() string
	workingDirectory func() (string, error)
	wait             func(context.Context) error
}

type downOutput struct {
	OperationID         string                   `json:"operation_id"`
	Project             string                   `json:"project"`
	Environment         string                   `json:"environment"`
	ComposeProjectName  string                   `json:"compose_project_name"`
	Status              domain.EnvironmentStatus `json:"status"`
	PreservedVolumes    []string                 `json:"preserved_volumes"`
	DeletedVolumes      []string                 `json:"deleted_volumes"`
	RemovedResources    []string                 `json:"removed_resources"`
	AllocationsRetained bool                     `json:"allocations_retained"`
	Forgotten           bool                     `json:"forgotten"`
	Problem             *domain.Problem          `json:"problem"`
}

func runDown(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies downDependencies) int {
	command, err := ParseDownCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock down [--project <name>] [--env <name>] [--volumes|--forget] [--json]")
		return 2
	}
	if dependencies.discover == nil || dependencies.client == nil || dependencies.requestID == nil {
		_, _ = fmt.Fprintln(stderr, "codock down is unavailable because its runtime dependencies are not configured.")
		return 1
	}
	request := daemon.DownRequest{
		RequestID: dependencies.requestID(), Project: command.Project, Environment: command.Environment,
		DeleteVolumes: command.DeleteVolumes, Forget: command.Forget,
	}
	if command.Project == "" {
		workingDirectory := "."
		if dependencies.workingDirectory != nil {
			workingDirectory, err = dependencies.workingDirectory()
			if err != nil {
				_, _ = fmt.Fprintln(stderr, "Codock could not determine the current directory.")
				return 2
			}
		}
		discovery, err := dependencies.discover(workingDirectory)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "Codock could not discover codock.yaml. Use --project to select one tracked project.")
			return 2
		}
		request.ProjectRoot = discovery.RootPath
	}
	accepted, err := dependencies.client.SubmitDown(ctx, request)
	if err != nil {
		return renderCommandError(stderr, err)
	}
	lastPhase := ""
	for {
		operation, err := dependencies.client.Operation(ctx, accepted.OperationID)
		if err != nil {
			return renderCommandError(stderr, err)
		}
		if operation.Status == domain.OperationStatusSucceeded || operation.Status == domain.OperationStatusFailed {
			output := mapDownOutput(operation)
			if command.JSON {
				if err := json.NewEncoder(stdout).Encode(output); err != nil {
					_, _ = fmt.Fprintln(stderr, "Codock could not encode the operation result.")
					return 1
				}
			} else {
				renderDownHuman(stdout, output)
			}
			return downExitCode(operation)
		}
		if operation.Phase != "" && operation.Phase != lastPhase {
			_, _ = fmt.Fprintf(stderr, "codock down: %s\n", operation.Phase)
			lastPhase = operation.Phase
		}
		if dependencies.wait != nil {
			if err := dependencies.wait(ctx); err != nil {
				return 1
			}
			continue
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 1
		case <-timer.C:
		}
	}
}

func mapDownOutput(operation daemon.OperationResponse) downOutput {
	output := downOutput{
		OperationID: operation.ID, Project: operation.Project, Environment: operation.Environment,
		ComposeProjectName: operation.ComposeProjectName, Problem: operation.Problem,
		PreservedVolumes: []string{}, DeletedVolumes: []string{}, RemovedResources: []string{},
	}
	if operation.Result != nil {
		output.Status = operation.Result.EnvironmentStatus
		output.PreservedVolumes = operation.Result.PreservedVolumes
		output.DeletedVolumes = operation.Result.DeletedVolumes
		output.RemovedResources = operation.Result.RemovedResources
		output.AllocationsRetained = operation.Result.AllocationsRetained
		output.Forgotten = operation.Result.Forgotten
	}
	return output
}

func renderDownHuman(writer io.Writer, output downOutput) {
	_, _ = fmt.Fprintf(writer, "Environment %s/%s is %s\n", output.Project, output.Environment, output.Status)
	_, _ = fmt.Fprintf(writer, "Compose project: %s\n", output.ComposeProjectName)
	if len(output.PreservedVolumes) > 0 {
		_, _ = fmt.Fprintln(writer, "Preserved volumes:")
		for _, volume := range output.PreservedVolumes {
			_, _ = fmt.Fprintf(writer, "  %s\n", volume)
		}
	}
	if output.Forgotten {
		_, _ = fmt.Fprintln(writer, "Retained identity released. Preserved data remains available through the Compose project above.")
	}
	if output.Problem != nil {
		renderProblemHuman(writer, output.Problem)
	}
}

func downExitCode(operation daemon.OperationResponse) int {
	if operation.Result == nil {
		return 1
	}
	switch operation.Result.EnvironmentStatus {
	case domain.EnvironmentStatusStopped:
		return 0
	case domain.EnvironmentStatusDegraded:
		return 3
	default:
		return 1
	}
}
