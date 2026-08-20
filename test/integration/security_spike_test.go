//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/diagnostics"
	"github.com/alereyleyva/codock/test/support"
)

func TestSecuritySpikeExternalDockerPeerCannotReachLoopbackListener(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}

	hostAddress := securitySpikeHostAddress(t)
	loopbackListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer loopbackListener.Close()
	loopbackServer := &http.Server{Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte("loopback"))
	})}
	defer loopbackServer.Close()
	go func() { _ = loopbackServer.Serve(loopbackListener) }()

	controlListener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer controlListener.Close()
	controlServer := &http.Server{Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte("external-peer-control"))
	})}
	defer controlServer.Close()
	go func() { _ = controlServer.Serve(controlListener) }()

	if output, err := securitySpikePeerRequest(ctx, hostAddress, controlListener.Addr().(*net.TCPAddr).Port); err != nil || strings.TrimSpace(string(output)) != "external-peer-control" {
		t.Skipf("Docker peer cannot reach the host LAN address, so this platform cannot provide external-peer evidence: %q, %v", output, err)
	}
	loopbackPort := loopbackListener.Addr().(*net.TCPAddr).Port
	if output, err := securitySpikePeerRequest(ctx, hostAddress, loopbackPort); err == nil {
		t.Fatalf("external Docker peer reached loopback-only listener through %s:%d: %s", hostAddress, loopbackPort, output)
	}
	response, err := http.Get("http://" + loopbackListener.Addr().String())
	if err != nil {
		t.Fatalf("local loopback request: %v", err)
	}
	_ = response.Body.Close()
}

func TestSecuritySpikeVPNAndRestrictedDockerRemainActionableWarnings(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*diagnostics.Boundaries)
		check  string
	}{
		{
			name: "VPN overlap",
			mutate: func(boundaries *diagnostics.Boundaries) {
				boundaries.VPN = func(context.Context) (bool, error) { return true, nil }
			},
			check: "vpn_conflict",
		},
		{
			name: "restricted rootless Docker",
			mutate: func(boundaries *diagnostics.Boundaries) {
				boundaries.Docker = func(context.Context) (diagnostics.DockerState, error) {
					return diagnostics.DockerState{Version: "28.5.1", Context: "rootless", Local: true, Rootless: true}, nil
				}
			},
			check: "rootless_docker",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			boundaries := healthyDiagnosticBoundaries()
			test.mutate(&boundaries)
			report := diagnostics.NewRunner(diagnostics.SystemChecks(boundaries)...).Run(context.Background())
			for _, check := range report.Checks {
				if check.Name != test.check {
					continue
				}
				if check.Status != diagnostics.StatusWarning || check.Confidence == "" || check.Remediation == "" {
					t.Fatalf("warning = %#v", check)
				}
				return
			}
			t.Fatalf("check %q was not run", test.check)
		})
	}
}

func TestSecuritySpikeCachedDependencyOperatesWithoutExternalNetwork(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(ctx, "docker", "image", "inspect", "busybox:1.37").CombinedOutput(); err != nil {
		t.Fatalf("offline spike requires the preinstalled busybox:1.37 image: %v: %s", err, output)
	}

	var proxyRequests atomic.Int64
	proxyListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := &http.Server{Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		proxyRequests.Add(1)
		http.Error(response, "external network disabled", http.StatusServiceUnavailable)
	})}
	defer proxy.Close()
	go func() { _ = proxy.Serve(proxyListener) }()
	proxyURL := "http://" + proxyListener.Addr().String()
	t.Setenv("HTTP_PROXY", proxyURL)
	t.Setenv("HTTPS_PROXY", proxyURL)
	t.Setenv("ALL_PROXY", proxyURL)
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")

	output, err := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "none", "busybox:1.37", "sh", "-c", "printf offline-operation").CombinedOutput()
	if err != nil || string(output) != "offline-operation" {
		t.Fatalf("offline cached-image operation = %q, %v", output, err)
	}
	if proxyRequests.Load() != 0 {
		t.Fatalf("offline operation attempted %d external proxy requests", proxyRequests.Load())
	}
}

func securitySpikePeerRequest(ctx context.Context, host string, port int) ([]byte, error) {
	url := fmt.Sprintf("http://%s:%d", host, port)
	return exec.CommandContext(ctx, "docker", "run", "--rm", "busybox:1.37", "wget", "-q", "-T", "3", "-O", "-", url).CombinedOutput()
}

func securitySpikeHostAddress(t *testing.T) string {
	t.Helper()
	connection, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 9})
	if err != nil {
		t.Fatalf("determine host non-loopback address: %v", err)
	}
	defer connection.Close()
	address, ok := connection.LocalAddr().(*net.UDPAddr)
	if !ok || address.IP == nil || address.IP.IsLoopback() || address.IP.IsUnspecified() {
		t.Fatalf("host has no usable non-loopback address: %v", connection.LocalAddr())
	}
	return address.IP.String()
}
