//go:build integration

package integration_test

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/test/support"
)

func TestManagedServiceRecreationEventRediscoversAndRebindsUpstream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	client, err := docker.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	name := fmt.Sprintf("codock-t095-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = exec.CommandContext(cleanupCtx, "docker", "rm", "--force", name).CombinedOutput()
	})
	manager := tcpproxy.NewManager()
	defer manager.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stableAddress := listener.Addr().String()
	started := false
	rebound := make(chan string, 8)
	eventCtx, stopEvents := context.WithCancel(ctx)
	defer stopEvents()
	source := &readyDockerEventSource{source: client, ready: make(chan struct{})}
	go func() {
		_ = reconcile.ObserveDockerEvents(eventCtx, source, "t095-installation", 10*time.Millisecond, func(_ domain.ID) {
			containers, listErr := client.ListManagedContainers(eventCtx, map[string]string{docker.LabelInstallation: "t095-installation", docker.LabelEnvironment: "t095-environment"})
			if listErr != nil || len(containers) != 1 || !containers[0].Running {
				return
			}
			binding, bindingErr := docker.DiscoverLoopbackBinding(containers[0], 6379, "tcp")
			if bindingErr != nil {
				return
			}
			upstream := net.JoinHostPort(binding.HostIP, strconv.Itoa(binding.HostPort))
			if !started {
				if manager.Add(eventCtx, "redis", listener, upstream) != nil {
					return
				}
				started = true
			} else if manager.SetUpstream("redis", upstream) != nil {
				return
			}
			rebound <- containers[0].ID
		})
	}()
	select {
	case <-source.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("Docker event subscription did not start")
	}
	runManagedRedis(t, ctx, name)
	firstID := waitForRebind(t, rebound, "")
	waitForRedisPong(t, stableAddress)
	runDocker(t, ctx, "rm", "--force", name)
	runManagedRedis(t, ctx, name)
	secondID := waitForRebind(t, rebound, firstID)
	waitForRedisPong(t, stableAddress)
	if secondID == firstID {
		t.Fatalf("recreated container ID = %s", secondID)
	}
}

type readyDockerEventSource struct {
	source *docker.Client
	ready  chan struct{}
	once   sync.Once
}

func (source *readyDockerEventSource) Subscribe(ctx context.Context, labels map[string]string) (<-chan docker.Event, <-chan error) {
	events, errs := source.source.Subscribe(ctx, labels)
	source.once.Do(func() { close(source.ready) })
	return events, errs
}

func runManagedRedis(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	runDocker(t, ctx, "run", "--detach", "--name", name,
		"--label", docker.LabelManaged+"=true",
		"--label", docker.LabelInstallation+"=t095-installation",
		"--label", docker.LabelEnvironment+"=t095-environment",
		"--label", docker.LabelGeneration+"=1",
		"--label", docker.LabelComposeProject+"=t095-project",
		"--label", docker.LabelComposeService+"=redis",
		"--publish", "127.0.0.1::6379/tcp", "redis:7-alpine")
}

func waitForRebind(t *testing.T, rebound <-chan string, previous string) string {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case id := <-rebound:
			if id != previous {
				return id
			}
		case <-deadline:
			t.Fatal("Docker event did not trigger upstream rediscovery")
		}
	}
}

func waitForRedisPong(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		connection, err := net.DialTimeout("tcp4", address, time.Second)
		if err == nil {
			_, err = connection.Write([]byte("*1\r\n$4\r\nPING\r\n"))
			if err == nil {
				_ = connection.SetReadDeadline(time.Now().Add(time.Second))
				response, readErr := bufio.NewReader(connection).ReadString('\n')
				err = readErr
				if err == nil && strings.TrimSpace(response) == "+PONG" {
					_ = connection.Close()
					return
				}
			}
			_ = connection.Close()
		}
		lastErr = err
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Redis did not recover through stable listener: %v", lastErr)
}
