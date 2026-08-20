package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/logging"
	"github.com/alereyleyva/codock/internal/reconcile"
)

type setupClient interface {
	PreviewSetup(context.Context) (daemon.SetupPreviewResponse, error)
	SubmitSetup(context.Context, daemon.SetupRequest) (daemon.OperationAcceptedResponse, error)
	Operation(context.Context, string) (daemon.OperationResponse, error)
}

type setupDependencies struct {
	client    setupClient
	requestID func() string
	elevate   func(context.Context, reconcile.ElevationRequest) error
	wait      func(context.Context) error
}

func runSetup(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies setupDependencies) int {
	command, err := ParseSetupCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock setup [--json]")
		return 2
	}
	if dependencies.client == nil || dependencies.requestID == nil {
		_, _ = fmt.Fprintln(stderr, "codock setup is unavailable because its runtime dependencies are not configured.")
		return 1
	}
	preview, err := dependencies.client.PreviewSetup(ctx)
	if err != nil {
		return renderCommandError(stderr, err)
	}
	if command.JSON {
		renderSetupPreview(stderr, preview)
	} else {
		renderSetupPreview(stdout, preview)
	}
	for _, change := range preview.Changes {
		if !change.Privileged || change.Status == reconcile.SetupChangeUnchanged {
			continue
		}
		if change.Elevation == nil || dependencies.elevate == nil {
			_, _ = fmt.Fprintln(stderr, "Codock cannot apply the proposed privileged setup change through a narrow elevation boundary.")
			return 1
		}
		if err := dependencies.elevate(ctx, *change.Elevation); err != nil {
			_, _ = fmt.Fprintf(stderr, "Codock could not authorize %s: %s\n", change.Name, logging.Redact(err.Error()))
			return 1
		}
	}
	accepted, err := dependencies.client.SubmitSetup(ctx, daemon.SetupRequest{RequestID: dependencies.requestID()})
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
			if operation.Result == nil || operation.Result.Setup == nil {
				_, _ = fmt.Fprintln(stderr, "Codock setup returned no setup result.")
				return 1
			}
			if command.JSON {
				if err := json.NewEncoder(stdout).Encode(operation.Result.Setup); err != nil {
					_, _ = fmt.Fprintln(stderr, "Codock could not encode the setup result.")
					return 1
				}
			} else {
				renderSetupHuman(stdout, *operation.Result.Setup)
			}
			if operation.Status == domain.OperationStatusSucceeded && operation.Result.Setup.Status == reconcile.SetupStatusReady {
				return 0
			}
			if operation.Problem != nil {
				renderProblemHuman(stderr, operation.Problem)
			}
			return 1
		}
		if operation.Phase != "" && operation.Phase != lastPhase {
			_, _ = fmt.Fprintf(stderr, "codock setup: %s\n", operation.Phase)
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

func renderSetupPreview(writer io.Writer, preview daemon.SetupPreviewResponse) {
	if len(preview.Changes) == 0 {
		return
	}
	_, _ = fmt.Fprintln(writer, "Setup preview:")
	for _, change := range preview.Changes {
		authority := "user"
		if change.Privileged {
			authority = "administrator"
		}
		_, _ = fmt.Fprintf(writer, "  [%s] %s\n", authority, change.Description)
	}
	_, _ = fmt.Fprintln(writer)
}

func renderSetupHuman(writer io.Writer, result daemon.SetupResponse) {
	if result.Status == reconcile.SetupStatusReady {
		_, _ = fmt.Fprintln(writer, "Codock setup is ready.")
		_, _ = fmt.Fprintln(writer, "Daily commands run as the current user.")
		return
	}
	_, _ = fmt.Fprintln(writer, "Codock setup failed.")
}

func authorizeSetupChange(ctx context.Context, request reconcile.ElevationRequest) error {
	if err := validateElevationRequest(request); err != nil {
		return err
	}
	arguments := append([]string{"--", request.Executable}, request.Arguments...)
	output, err := exec.CommandContext(ctx, "/usr/bin/sudo", arguments...).CombinedOutput()
	if err == nil {
		return nil
	}
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, detail)
}

func validateElevationRequest(request reconcile.ElevationRequest) error {
	_, paths, err := hosthelper.DefaultRuntimeProfile(app.CurrentInstallMode())
	if err != nil {
		return err
	}
	if request.Executable != paths.HelperPath {
		return errors.New("setup elevation executable is not the fixed installed host helper")
	}
	if len(request.Arguments) != 7 || request.Arguments[0] != "enroll" {
		return errors.New("setup elevation is limited to the fixed host-helper enrollment command")
	}
	allowed := map[string]bool{"--installation": true, "--uid": true, "--loopback-cidr": true}
	seen := make(map[string]bool, 3)
	for index := 1; index < len(request.Arguments); index += 2 {
		name, value := request.Arguments[index], request.Arguments[index+1]
		if !allowed[name] || seen[name] || value == "" || strings.HasPrefix(value, "-") || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return errors.New("setup elevation contains an invalid host-helper enrollment argument")
		}
		seen[name] = true
	}
	if len(seen) != len(allowed) {
		return errors.New("setup elevation omits a required host-helper enrollment argument")
	}
	return nil
}
