//go:build integration

package integration_test

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

var spikeLoopbackAddresses = []string{"127.80.1.10", "127.80.1.11"}

func TestLoopbackBindPlatformBehavior(t *testing.T) {
	t.Logf("platform=%s/%s addresses=%s", runtime.GOOS, runtime.GOARCH, strings.Join(spikeLoopbackAddresses, ","))

	switch runtime.GOOS {
	case "linux":
		t.Run("direct_127_8_bind", testLinuxDirectLoopbackBind)
	case "darwin":
		t.Run("without_explicit_aliases", testDarwinUnaliasedLoopbackBind)
		t.Run("with_explicit_32_aliases", testDarwinAliasedLoopbackBind)
	default:
		t.Fatalf("T030 has no expected arbitrary loopback result for %s", runtime.GOOS)
	}
}

func testLinuxDirectLoopbackBind(t *testing.T) {
	port := availableLoopbackPort(t)
	listeners, err := listenOnSpikeAddresses(port)
	if err != nil {
		t.Fatalf("Linux direct 127/8 bind failed: %v", err)
	}
	closeListeners(t, listeners)

	t.Logf("EXPECTED_PLATFORM_RESULT: Linux bound %s and %s simultaneously on port %d without aliases", spikeLoopbackAddresses[0], spikeLoopbackAddresses[1], port)
}

func testDarwinUnaliasedLoopbackBind(t *testing.T) {
	prefixes := darwinLoopbackIPv4Prefixes(t)
	for _, address := range spikeLoopbackAddresses {
		if prefix, exists := prefixes[address]; exists {
			t.Skipf("no-alias precondition unavailable: lo0 already has %s/%d; no host changes attempted", address, prefix)
		}
	}

	port := availableLoopbackPort(t)
	for _, address := range spikeLoopbackAddresses {
		listener, err := net.Listen("tcp4", net.JoinHostPort(address, fmt.Sprint(port)))
		if err == nil {
			_ = listener.Close()
			t.Fatalf("macOS unexpectedly bound unaliased address %s:%d; revisit the explicit-alias requirement", address, port)
		}
		if !errors.Is(err, syscall.EADDRNOTAVAIL) {
			t.Fatalf("macOS unaliased bind %s:%d returned %v, want EADDRNOTAVAIL", address, port, err)
		}
		t.Logf("EXPECTED_PLATFORM_RESULT: macOS rejected unaliased bind %s:%d with EADDRNOTAVAIL: %v", address, port, err)
	}
}

func testDarwinAliasedLoopbackBind(t *testing.T) {
	prefixes := darwinLoopbackIPv4Prefixes(t)
	var missing []string
	for _, address := range spikeLoopbackAddresses {
		if prefix, exists := prefixes[address]; !exists || prefix != 32 {
			missing = append(missing, address+"/32")
		}
	}
	if len(missing) > 0 {
		t.Fatalf("CAPABILITY_UNAVAILABLE: lo0 lacks pre-provisioned aliases %s; T030 requires helper-backed alias validation before implementation can continue", strings.Join(missing, ", "))
	}

	port := availableLoopbackPort(t)
	listeners, err := listenOnSpikeAddresses(port)
	if err != nil {
		t.Fatalf("macOS bind with explicit lo0 /32 aliases failed: %v", err)
	}
	closeListeners(t, listeners)

	t.Logf("CAPABILITY_VERIFIED: macOS bound %s and %s simultaneously on port %d using existing lo0 /32 aliases", spikeLoopbackAddresses[0], spikeLoopbackAddresses[1], port)
}

func availableLoopbackPort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("select loopback port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release selected loopback port %d: %v", port, err)
	}
	return port
}

func listenOnSpikeAddresses(port int) ([]net.Listener, error) {
	listeners := make([]net.Listener, 0, len(spikeLoopbackAddresses))
	for _, address := range spikeLoopbackAddresses {
		listener, err := net.Listen("tcp4", net.JoinHostPort(address, fmt.Sprint(port)))
		if err != nil {
			for _, openedListener := range listeners {
				_ = openedListener.Close()
			}
			return nil, fmt.Errorf("listen on %s:%d: %w", address, port, err)
		}
		listeners = append(listeners, listener)
	}
	return listeners, nil
}

func closeListeners(t *testing.T, listeners []net.Listener) {
	t.Helper()

	for _, listener := range listeners {
		if err := listener.Close(); err != nil {
			t.Errorf("close %s: %v", listener.Addr(), err)
		}
	}
}

func darwinLoopbackIPv4Prefixes(t *testing.T) map[string]int {
	t.Helper()

	loopback, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatalf("inspect lo0: %v", err)
	}
	addresses, err := loopback.Addrs()
	if err != nil {
		t.Fatalf("list lo0 addresses: %v", err)
	}
	prefixes := make(map[string]int)
	for _, address := range addresses {
		ip, network, err := net.ParseCIDR(address.String())
		if err != nil || ip.To4() == nil {
			continue
		}
		prefix, _ := network.Mask.Size()
		prefixes[ip.String()] = prefix
	}
	t.Logf("lo0 IPv4 prefixes=%v", prefixes)
	return prefixes
}
