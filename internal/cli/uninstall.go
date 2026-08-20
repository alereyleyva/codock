package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
)

type uninstallClient interface {
	SubmitUninstall(context.Context, daemon.UninstallRequest) (daemon.OperationAcceptedResponse, error)
	Operation(context.Context, string) (daemon.OperationResponse, error)
}

type uninstallDependencies struct {
	client    uninstallClient
	requestID func() string
	wait      func(context.Context) error
}

func runUninstall(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies uninstallDependencies) int {
	command, err := ParseUninstallCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock uninstall [--json]")
		return 2
	}
	if dependencies.client == nil || dependencies.requestID == nil {
		_, _ = fmt.Fprintln(stderr, "codock uninstall is unavailable because its runtime dependencies are not configured.")
		return 1
	}
	accepted, err := dependencies.client.SubmitUninstall(ctx, daemon.UninstallRequest{RequestID: dependencies.requestID()})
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
			if operation.Result == nil || operation.Result.Uninstall == nil {
				if operation.Problem != nil {
					return renderCommandError(stderr, operation.Problem)
				}
				_, _ = fmt.Fprintln(stderr, "Codock uninstall returned no uninstall result.")
				return 1
			}
			result := *operation.Result.Uninstall
			if command.JSON {
				if err := json.NewEncoder(stdout).Encode(result); err != nil {
					_, _ = fmt.Fprintln(stderr, "Codock could not encode the uninstall result.")
					return 1
				}
			} else {
				renderUninstallHuman(stdout, result)
			}
			if operation.Status == domain.OperationStatusSucceeded && result.Status == reconcile.UninstallStatusRemoved {
				return 0
			}
			return 1
		}
		if operation.Phase != "" && operation.Phase != lastPhase {
			_, _ = fmt.Fprintf(stderr, "codock uninstall: %s\n", operation.Phase)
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

func renderUninstallHuman(writer io.Writer, result daemon.UninstallResponse) {
	if len(result.ResidualActions) == 0 {
		_, _ = fmt.Fprintln(writer, "Codock was removed.")
	} else if len(result.ResidualActions) == 1 {
		_, _ = fmt.Fprintln(writer, "Codock was removed with one manual action required.")
	} else {
		_, _ = fmt.Fprintf(writer, "Codock was removed with %d manual actions required.\n", len(result.ResidualActions))
	}
	for _, residual := range result.ResidualActions {
		_, _ = fmt.Fprintln(writer)
		_, _ = fmt.Fprintf(writer, "%s %s\n", residual.Resource, residual.Message)
		_, _ = fmt.Fprintln(writer, residual.Remediation)
	}
	for _, preserved := range result.PreservedProjectData {
		_, _ = fmt.Fprintf(writer, "%s was preserved.\n", preserved)
	}
}
