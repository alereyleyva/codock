package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
)

type upClient interface {
	SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error)
	Operation(context.Context, string) (daemon.OperationResponse, error)
}

var environmentFlagPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

type upDependencies struct {
	discover         func(string) (manifest.Discovery, error)
	client           upClient
	requestID        func() string
	workingDirectory func() (string, error)
	wait             func(context.Context) error
}

func runUp(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies upDependencies) int {
	flags := flag.NewFlagSet("up", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	environment := flags.String("env", "main", "environment name")
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || !environmentFlagPattern.MatchString(*environment) {
		_, _ = fmt.Fprintln(stderr, "Usage: codock up [--env <name>] [--json]")
		return 2
	}
	if dependencies.discover == nil || dependencies.client == nil || dependencies.requestID == nil {
		_, _ = fmt.Fprintln(stderr, "codock up is unavailable because its runtime dependencies are not configured.")
		return 1
	}
	workingDirectory := "."
	if dependencies.workingDirectory != nil {
		var err error
		workingDirectory, err = dependencies.workingDirectory()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "Codock could not determine the current directory.")
			return 2
		}
	}
	discovery, err := dependencies.discover(workingDirectory)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Codock could not find a valid nearest-ancestor codock.yaml.")
		return 2
	}
	accepted, err := dependencies.client.SubmitUp(ctx, daemon.UpRequest{
		RequestID: dependencies.requestID(), ProjectRoot: discovery.RootPath,
		ManifestPath: discovery.ManifestPath, Environment: *environment,
	})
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
			if *jsonOutput {
				if err := renderUpJSON(stdout, operation); err != nil {
					_, _ = fmt.Fprintln(stderr, "Codock could not encode the operation result.")
					return 1
				}
			} else {
				renderUpHuman(stdout, operation)
			}
			return upExitCode(operation)
		}
		if operation.Phase != "" && operation.Phase != lastPhase {
			_, _ = fmt.Fprintf(stderr, "codock up: %s\n", operation.Phase)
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

func upExitCode(operation daemon.OperationResponse) int {
	if operation.Result == nil {
		return 1
	}
	switch operation.Result.EnvironmentStatus {
	case domain.EnvironmentStatusReady:
		return 0
	case domain.EnvironmentStatusDegraded:
		return 3
	default:
		return 1
	}
}

func newRequestID() string {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return fmt.Sprintf("codock-%d", time.Now().UnixNano())
	}
	return "codock-" + hex.EncodeToString(value)
}

func renderCommandError(stderr io.Writer, err error) int {
	var problem *domain.Problem
	if errors.As(err, &problem) {
		_, _ = fmt.Fprintln(stderr, problem.Message)
		if problem.Remediation != "" {
			_, _ = fmt.Fprintln(stderr, problem.Remediation)
		}
		if problem.Code == domain.ErrorCodeInvalidArgument || problem.Code == domain.ErrorCodeProtocolConflict {
			return 2
		}
		return 1
	}
	_, _ = fmt.Fprintln(stderr, "Codock could not communicate with the local daemon.")
	return 1
}
