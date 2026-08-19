//go:build e2e

package e2e_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/test/support"
	"github.com/jackc/pgx/v5"
)

func TestContainerRestartRebindsStableEndpointsWithinThirtySeconds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	harness := newRecoveryHostHarness(t, ctx)
	root := fixtureRoot(t, "project-a")
	result, err := harness.Up(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	models, err := harness.store.ListEnvironmentReadModels(ctx, "project-a", "main")
	if err != nil || len(models) != 1 {
		t.Fatalf("tracked environment = %v, %v", models, err)
	}
	beforeEndpoints, err := harness.store.EndpointsByEnvironment(ctx, models[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeUpdatedAt := beforeEndpoints[0].UpdatedAt
	command := exec.CommandContext(ctx, "docker", "restart", result.ComposeProjectName+"-redis-1")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("restart Compose service: %v: %s", err, output)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if recoveryEndpointsReachable(ctx, harness, result) {
			models, err := harness.store.ListEnvironmentReadModels(ctx, "project-a", "main")
			if err == nil && len(models) == 1 && models[0].Status == result.Status {
				afterEndpoints, endpointErr := harness.store.EndpointsByEnvironment(ctx, models[0].ID)
				if endpointErr == nil && len(afterEndpoints) > 0 && afterEndpoints[0].UpdatedAt.After(beforeUpdatedAt) {
					if stableEndpointIdentities(ctx, harness, beforeEndpoints) {
						return
					}
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("restarted service did not recover through stable endpoints within 30 seconds")
}

func TestDaemonRestartRestoresRoutesListenersAndStatusesWithinThirtySeconds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	harness := newRecoveryHostHarness(t, ctx)
	result, err := harness.Up(ctx, fixtureRoot(t, "project-a"))
	if err != nil {
		t.Fatal(err)
	}
	wantEndpoints := append([]daemonEndpoint(nil), endpointSnapshot(result)...)
	models, err := harness.store.ListEnvironmentReadModels(ctx, "project-a", "main")
	if err != nil || len(models) != 1 {
		t.Fatalf("tracked environment = %v, %v", models, err)
	}
	beforeEndpoints, err := harness.store.EndpointsByEnvironment(ctx, models[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	harness.RestartDaemon(t)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if recoveryEndpointsReachable(ctx, harness, result) {
			models, queryErr := harness.store.ListEnvironmentReadModels(ctx, "project-a", "main")
			if queryErr == nil && len(models) == 1 && models[0].Status == result.Status && reflect.DeepEqual(endpointSnapshot(result), wantEndpoints) && stableEndpointIdentities(ctx, harness, beforeEndpoints) {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("daemon restart did not restore stable endpoints within 30 seconds")
}

func stableEndpointIdentities(ctx context.Context, harness *injectedHostHarness, before []domain.Endpoint) bool {
	for _, expected := range before {
		current, err := harness.store.Endpoint(ctx, expected.ID)
		if err != nil || current.Hostname != expected.Hostname || current.PublicIP != expected.PublicIP || current.PublicPort != expected.PublicPort {
			return false
		}
		if expected.Kind != domain.EndpointKindTCP {
			continue
		}
		beforeAllocation, err := harness.store.IPAllocation(ctx, expected.ID)
		if err != nil || beforeAllocation.Address != expected.PublicIP || beforeAllocation.ReleasedAt != nil {
			return false
		}
	}
	return true
}

func TestDockerRestartRestoresStableEndpointsWithinThirtySeconds(t *testing.T) {
	commandText := strings.TrimSpace(os.Getenv("CODOCK_E2E_DOCKER_RESTART_COMMAND"))
	if commandText == "" {
		t.Skip("set CODOCK_E2E_DOCKER_RESTART_COMMAND on a disposable release host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	harness := newRecoveryHostHarness(t, ctx)
	result, err := harness.Up(ctx, fixtureRoot(t, "project-a"))
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(ctx, "sh", "-c", commandText).CombinedOutput(); err != nil {
		t.Fatalf("restart Docker: %v: %s", err, output)
	}
	readyDeadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(readyDeadline) {
		probeCtx, probeCancel := context.WithTimeout(ctx, 5*time.Second)
		err = support.RequireDocker(probeCtx)
		probeCancel()
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		t.Fatalf("Docker did not become ready: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if recoveryEndpointsReachable(ctx, harness, result) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("Docker restart did not restore stable endpoints within 30 seconds after readiness")
}

type daemonEndpoint struct {
	Name   string
	Host   string
	Port   int
	Scheme string
}

func endpointSnapshot(result e2eResult) []daemonEndpoint {
	endpoints := make([]daemonEndpoint, 0, len(result.Endpoints))
	for _, endpoint := range result.Endpoints {
		endpoints = append(endpoints, daemonEndpoint{Name: endpoint.Name, Host: endpoint.Host, Port: endpoint.Port, Scheme: endpoint.Scheme})
	}
	return endpoints
}

func recoveryEndpointsReachable(ctx context.Context, harness *injectedHostHarness, result e2eResult) bool {
	for _, endpoint := range result.Endpoints {
		address := harness.host.addressForHostname(endpoint.Host)
		if address == "" {
			return false
		}
		switch endpoint.Name {
		case "web", "api":
			request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
			request.Host = endpoint.Host
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return false
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusOK {
				return false
			}
		case "db":
			connection, err := pgx.Connect(ctx, "postgres://postgres@"+address+"/codock?sslmode=disable")
			if err != nil {
				return false
			}
			var value int
			err = connection.QueryRow(ctx, "SELECT 1").Scan(&value)
			_ = connection.Close(ctx)
			if err != nil || value != 1 {
				return false
			}
		case "redis":
			if response, err := redisCommand(address, "PING"); err != nil || response != "PONG" {
				return false
			}
		}
	}
	return true
}
