package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestRunSetupInstallsDaemonAndRetriesConnection(t *testing.T) {
	client := &bootstrappedSetupClient{}
	dialAttempts := 0
	installCalls := 0
	waitCalls := 0
	dependencies := runDependencies{
		dial: func(context.Context, daemon.ClientOptions) (daemonClient, error) {
			dialAttempts++
			if dialAttempts < 3 {
				return nil, errors.New("daemon unavailable")
			}
			return client, nil
		},
		installDaemon: func(context.Context) error {
			installCalls++
			return nil
		},
		waitDaemonRetry: func(context.Context) error {
			waitCalls++
			return nil
		},
	}
	var stdout, stderr bytes.Buffer

	exit := runCLI(context.Background(), []string{"setup"}, &stdout, &stderr, dependencies)

	if exit != 0 || !strings.Contains(stdout.String(), "Codock setup is ready.") || stderr.Len() != 0 {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exit, stdout.String(), stderr.String())
	}
	if dialAttempts != 3 || installCalls != 1 || waitCalls != 1 || !client.closed {
		t.Fatalf("dial attempts = %d, install calls = %d, wait calls = %d, closed = %t", dialAttempts, installCalls, waitCalls, client.closed)
	}
}

func TestRunDoesNotInstallDaemonForOtherClientCommands(t *testing.T) {
	installCalls := 0
	dependencies := runDependencies{
		dial: func(context.Context, daemon.ClientOptions) (daemonClient, error) {
			return nil, errors.New("daemon unavailable")
		},
		installDaemon: func(context.Context) error {
			installCalls++
			return nil
		},
	}

	assertDaemonCommunicationFailure(t, []string{"ps"}, dependencies)
	if installCalls != 0 {
		t.Fatalf("install calls = %d, want 0", installCalls)
	}
}

func TestRunSetupDoesNotInstallReachableDaemon(t *testing.T) {
	client := &bootstrappedSetupClient{}
	installCalls := 0
	dependencies := runDependencies{
		dial: func(context.Context, daemon.ClientOptions) (daemonClient, error) {
			return client, nil
		},
		installDaemon: func(context.Context) error {
			installCalls++
			return nil
		},
	}
	var stdout, stderr bytes.Buffer

	exit := runCLI(context.Background(), []string{"setup"}, &stdout, &stderr, dependencies)

	if exit != 0 || installCalls != 0 || !client.closed {
		t.Fatalf("exit = %d, install calls = %d, closed = %t, stderr = %q", exit, installCalls, client.closed, stderr.String())
	}
}

type bootstrappedSetupClient struct {
	daemonClient
	closed bool
}

func (client *bootstrappedSetupClient) PreviewSetup(context.Context) (daemon.SetupPreviewResponse, error) {
	return daemon.SetupPreviewResponse{}, nil
}

func (client *bootstrappedSetupClient) SubmitSetup(context.Context, daemon.SetupRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{OperationID: "setup", Status: domain.OperationStatusQueued}, nil
}

func (client *bootstrappedSetupClient) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{
		ID:     "setup",
		Action: domain.OperationActionSetup,
		Status: domain.OperationStatusSucceeded,
		Result: &daemon.OperationResult{Setup: &daemon.SetupResponse{Status: "ready"}},
	}, nil
}

func (client *bootstrappedSetupClient) Close() {
	client.closed = true
}
