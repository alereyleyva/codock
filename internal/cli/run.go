package cli

import (
	"context"
	"io"
	"os"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/manifest"
)

type DaemonClient interface {
	upClient
	ListEnvironments(context.Context, string, string) (daemon.EnvironmentListResponse, error)
	Endpoint(context.Context, string, string) (daemon.EndpointResponse, error)
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "setup" && !invalidClientCommand(args) && os.Geteuid() == 0 {
		_, _ = io.WriteString(stderr, "Do not run codock setup as root. Codock elevates only the fixed host-helper enrollment command.\n")
		return 1
	}
	if len(args) > 0 && (args[0] == "setup" || args[0] == "uninstall" || args[0] == "up" || args[0] == "down" || args[0] == "ps" || args[0] == "endpoint" || args[0] == "doctor") {
		if invalidClientCommand(args) {
			switch args[0] {
			case "setup":
				return runSetup(ctx, args[1:], stdout, stderr, setupDependencies{})
			case "uninstall":
				return runUninstall(ctx, args[1:], stdout, stderr, uninstallDependencies{})
			case "up":
				return runUp(ctx, args[1:], stdout, stderr, upDependencies{})
			case "down":
				return runDown(ctx, args[1:], stdout, stderr, downDependencies{})
			case "ps":
				return runPS(ctx, args[1:], stdout, stderr, nil)
			case "endpoint":
				return runEndpoint(ctx, args[1:], stdout, stderr, nil)
			case "doctor":
				return runDoctor(ctx, args[1:], stdout, stderr, nil)
			}
		}
		client, err := daemon.Dial(ctx, daemon.ClientOptions{BuildInfo: app.CurrentBuildInfo()})
		if err != nil {
			return renderCommandError(stderr, err)
		}
		defer client.Close()
		return RunWithClient(ctx, args, stdout, stderr, client)
	}
	return run(ctx, args, stdout, stderr, productionDaemonDependencies())
}

func invalidClientCommand(args []string) bool {
	switch args[0] {
	case "setup":
		_, err := ParseSetupCommand(args[1:])
		return err != nil
	case "uninstall":
		_, err := ParseUninstallCommand(args[1:])
		return err != nil
	case "up":
		_, err := ParseUpCommand(args[1:])
		return err != nil
	case "down":
		_, err := ParseDownCommand(args[1:])
		return err != nil
	case "ps":
		_, err := ParsePSCommand(args[1:])
		return err != nil
	case "endpoint":
		_, err := ParseEndpointCommand(args[1:])
		return err != nil
	case "doctor":
		_, err := ParseDoctorCommand(args[1:])
		return err != nil
	default:
		return false
	}
}

func RunWithClient(ctx context.Context, args []string, stdout, stderr io.Writer, client DaemonClient) int {
	if len(args) == 0 || client == nil {
		_, _ = io.WriteString(stderr, "Usage: codock <setup|uninstall|up|down|ps|endpoint|doctor|daemon>\n")
		return 2
	}
	switch args[0] {
	case "setup":
		setup, ok := client.(setupClient)
		if !ok {
			return runSetup(ctx, args[1:], stdout, stderr, setupDependencies{})
		}
		return runSetup(ctx, args[1:], stdout, stderr, setupDependencies{client: setup, requestID: newRequestID, elevate: authorizeSetupChange})
	case "uninstall":
		uninstall, ok := client.(uninstallClient)
		if !ok {
			return runUninstall(ctx, args[1:], stdout, stderr, uninstallDependencies{})
		}
		dependencies := uninstallDependencies{client: uninstall, requestID: newRequestID}
		if finalization, ok := client.(uninstallFinalizationClient); ok {
			dependencies.finalize = func(ctx context.Context) error { return finalizeProductionUninstall(ctx, finalization) }
		}
		return runUninstall(ctx, args[1:], stdout, stderr, dependencies)
	case "up":
		return runUp(ctx, args[1:], stdout, stderr, upDependencies{
			discover:         manifest.Discover,
			client:           client,
			requestID:        newRequestID,
			workingDirectory: func() (string, error) { return os.Getwd() },
		})
	case "down":
		down, ok := client.(downClient)
		if !ok {
			return runDown(ctx, args[1:], stdout, stderr, downDependencies{})
		}
		return runDown(ctx, args[1:], stdout, stderr, downDependencies{
			discover: manifest.Discover, client: down, requestID: newRequestID,
			workingDirectory: func() (string, error) { return os.Getwd() },
		})
	case "ps":
		return runPS(ctx, args[1:], stdout, stderr, client)
	case "endpoint":
		return runEndpoint(ctx, args[1:], stdout, stderr, client)
	case "doctor":
		doctor, ok := client.(doctorClient)
		if !ok {
			return runDoctor(ctx, args[1:], stdout, stderr, nil)
		}
		return runDoctor(ctx, args[1:], stdout, stderr, doctor)
	default:
		_, _ = io.WriteString(stderr, "Usage: codock <setup|uninstall|up|down|ps|endpoint|doctor|daemon>\n")
		return 2
	}
}
