//go:build integration

package integration_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	tcpproxy "github.com/alereyleyva/codock/internal/proxy/tcp"
)

func TestTCPProxyPreservesBidirectionalForwardingAndHalfClose(t *testing.T) {
	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = upstream.Close() })

	serverResult := make(chan error, 1)
	go func() {
		connection, acceptErr := upstream.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer connection.Close()
		if _, writeErr := io.WriteString(connection, "server-ready\n"); writeErr != nil {
			serverResult <- writeErr
			return
		}
		request, readErr := io.ReadAll(connection)
		if readErr != nil {
			serverResult <- readErr
			return
		}
		_, writeErr := fmt.Fprintf(connection, "after-eof:%s", request)
		serverResult <- writeErr
	}()

	listener := listenTCP(t, "tcp4", "127.0.0.1:0")
	manager := newTCPProxyManager(t)
	if err := manager.Add(context.Background(), "half-close", listener, upstream.Addr().String()); err != nil {
		t.Fatalf("add proxy: %v", err)
	}

	connection := dialTCP(t, listener.Addr().String())
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(connection)
	if ready, err := reader.ReadString('\n'); err != nil || ready != "server-ready\n" {
		t.Fatalf("server greeting = %q, err = %v", ready, err)
	}
	if _, err := io.WriteString(connection, "client-request"); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if err := connection.CloseWrite(); err != nil {
		t.Fatalf("half-close client connection: %v", err)
	}
	response, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read response after half-close: %v", err)
	}
	if string(response) != "after-eof:client-request" {
		t.Fatalf("response = %q", response)
	}
	if err := receiveTCPWithin(t, serverResult); err != nil {
		t.Fatalf("synthetic server: %v", err)
	}
}

func TestTCPProxyReplacesUpstreamForNewConnections(t *testing.T) {
	firstUpstream := startIdentityUpstream(t, "first", 1)
	secondUpstream := startIdentityUpstream(t, "second", 1)
	listener := listenTCP(t, "tcp4", "127.0.0.1:0")
	manager := newTCPProxyManager(t)
	if err := manager.Add(context.Background(), "replace", listener, firstUpstream); err != nil {
		t.Fatalf("add proxy: %v", err)
	}

	firstConnection := dialTCP(t, listener.Addr().String())
	defer firstConnection.Close()
	firstReader := bufio.NewReader(firstConnection)
	if greeting := readTCPLineWithin(t, firstReader); greeting != "first\n" {
		t.Fatalf("first greeting = %q", greeting)
	}

	if err := manager.SetUpstream("replace", secondUpstream); err != nil {
		t.Fatalf("replace upstream: %v", err)
	}
	secondConnection := dialTCP(t, listener.Addr().String())
	defer secondConnection.Close()
	secondReader := bufio.NewReader(secondConnection)
	if greeting := readTCPLineWithin(t, secondReader); greeting != "second\n" {
		t.Fatalf("replacement greeting = %q", greeting)
	}

	assertIdentityResponse(t, firstConnection, firstReader, "request-one", "first:request-one")
	assertIdentityResponse(t, secondConnection, secondReader, "request-two", "second:request-two")
}

func TestTCPProxyCancellationClosesListenerAndActiveConnections(t *testing.T) {
	upstream := startIdentityUpstream(t, "cancel", 1)
	listener := listenTCP(t, "tcp4", "127.0.0.1:0")
	address := listener.Addr().String()
	manager := newTCPProxyManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	if err := manager.Add(ctx, "cancel", listener, upstream); err != nil {
		t.Fatalf("add proxy: %v", err)
	}

	connection := dialTCP(t, address)
	defer connection.Close()
	reader := bufio.NewReader(connection)
	if greeting := readTCPLineWithin(t, reader); greeting != "cancel\n" {
		t.Fatalf("greeting = %q", greeting)
	}
	cancel()
	if err := connection.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("active connection remained open after cancellation")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		probe, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err != nil {
			break
		}
		_ = probe.Close()
		if time.Now().After(deadline) {
			t.Fatal("listener remained open after cancellation")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTCPProxyIsolatesPostgreSQLOnCanonicalPort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	requireDocker(t, ctx)

	firstContainer := startContainer(t, ctx, "postgres-a", postgresImage, 5432,
		"POSTGRES_HOST_AUTH_METHOD=trust", "POSTGRES_DB=postgres")
	secondContainer := startContainer(t, ctx, "postgres-b", postgresImage, 5432,
		"POSTGRES_HOST_AUTH_METHOD=trust", "POSTGRES_DB=postgres")
	firstUpstream := publishedLoopbackEndpoint(t, ctx, firstContainer, 5432)
	secondUpstream := publishedLoopbackEndpoint(t, ctx, secondContainer, 5432)
	listeners := listenOnCanonicalPort(t, 5432)
	manager := newTCPProxyManager(t)
	if err := manager.Add(ctx, "postgres-a", listeners[0], firstUpstream); err != nil {
		t.Fatalf("add first PostgreSQL proxy: %v", err)
	}
	if err := manager.Add(ctx, "postgres-b", listeners[1], secondUpstream); err != nil {
		t.Fatalf("add second PostgreSQL proxy: %v", err)
	}

	for index, address := range []string{listeners[0].Addr().String(), listeners[1].Addr().String()} {
		if err := retryFor(45*time.Second, func() error {
			_, queryErr := postgreSQLQuery(address, "SELECT 1")
			return queryErr
		}); err != nil {
			t.Fatalf("wait for PostgreSQL %d through %s: %v", index+1, address, err)
		}
	}
	initializePostgreSQLMarker(t, listeners[0].Addr().String(), "project-a")
	initializePostgreSQLMarker(t, listeners[1].Addr().String(), "project-b")
	assertPostgreSQLMarker(t, listeners[0].Addr().String(), "project-a")
	assertPostgreSQLMarker(t, listeners[1].Addr().String(), "project-b")
}

func TestTCPProxyIsolatesRedisOnCanonicalPort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	requireDocker(t, ctx)

	firstContainer := startContainer(t, ctx, "redis-a", redisImage, 6379)
	secondContainer := startContainer(t, ctx, "redis-b", redisImage, 6379)
	firstUpstream := publishedLoopbackEndpoint(t, ctx, firstContainer, 6379)
	secondUpstream := publishedLoopbackEndpoint(t, ctx, secondContainer, 6379)
	listeners := listenOnCanonicalPort(t, 6379)
	manager := newTCPProxyManager(t)
	if err := manager.Add(ctx, "redis-a", listeners[0], firstUpstream); err != nil {
		t.Fatalf("add first Redis proxy: %v", err)
	}
	if err := manager.Add(ctx, "redis-b", listeners[1], secondUpstream); err != nil {
		t.Fatalf("add second Redis proxy: %v", err)
	}

	for index, address := range []string{listeners[0].Addr().String(), listeners[1].Addr().String()} {
		if err := retryFor(30*time.Second, func() error {
			response, commandErr := redisCommand(address, "PING")
			if commandErr != nil {
				return commandErr
			}
			if response != "PONG" {
				return fmt.Errorf("PING response = %q", response)
			}
			return nil
		}); err != nil {
			t.Fatalf("wait for Redis %d through %s: %v", index+1, address, err)
		}
	}
	assertRedisCommand(t, listeners[0].Addr().String(), "OK", "SET", "codock:t040", "project-a")
	assertRedisCommand(t, listeners[1].Addr().String(), "OK", "SET", "codock:t040", "project-b")
	assertRedisCommand(t, listeners[0].Addr().String(), "project-a", "GET", "codock:t040")
	assertRedisCommand(t, listeners[1].Addr().String(), "project-b", "GET", "codock:t040")
}

func newTCPProxyManager(t *testing.T) *tcpproxy.Manager {
	t.Helper()
	manager := tcpproxy.NewManager()
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Errorf("close TCP proxy manager: %v", err)
		}
	})
	return manager
}

func listenTCP(t *testing.T, network, address string) net.Listener {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatalf("listen on %s %s: %v", network, address, err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func listenOnCanonicalPort(t *testing.T, port int) [2]net.Listener {
	t.Helper()
	return [2]net.Listener{
		listenTCP(t, "tcp4", net.JoinHostPort("127.0.0.1", fmt.Sprint(port))),
		listenTCP(t, "tcp6", net.JoinHostPort("::1", fmt.Sprint(port))),
	}
}

func startIdentityUpstream(t *testing.T, identity string, connectionCount int) string {
	t.Helper()
	listener := listenTCP(t, "tcp4", "127.0.0.1:0")
	result := make(chan error, connectionCount)
	go func() {
		for range connectionCount {
			connection, err := listener.Accept()
			if err != nil {
				result <- err
				continue
			}
			go func() {
				defer connection.Close()
				if _, err := fmt.Fprintln(connection, identity); err != nil {
					result <- err
					return
				}
				request, err := io.ReadAll(connection)
				if err == nil && len(request) > 0 {
					_, err = fmt.Fprintf(connection, "%s:%s", identity, request)
				}
				result <- err
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		for range connectionCount {
			if err := receiveTCPWithin(t, result); err != nil && !isClosedNetworkError(err) {
				t.Errorf("%s upstream: %v", identity, err)
			}
		}
	})
	return listener.Addr().String()
}

func assertIdentityResponse(t *testing.T, connection *net.TCPConn, reader *bufio.Reader, request, want string) {
	t.Helper()
	if _, err := io.WriteString(connection, request); err != nil {
		t.Fatalf("write %s: %v", request, err)
	}
	if err := connection.CloseWrite(); err != nil {
		t.Fatalf("half-close %s: %v", request, err)
	}
	response, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read %s response: %v", request, err)
	}
	if string(response) != want {
		t.Fatalf("response = %q, want %q", response, want)
	}
}

func initializePostgreSQLMarker(t *testing.T, address, marker string) {
	t.Helper()
	query := fmt.Sprintf("DROP TABLE IF EXISTS codock_t040; CREATE TABLE codock_t040 (value text); INSERT INTO codock_t040 VALUES ('%s')", marker)
	if _, err := postgreSQLQuery(address, query); err != nil {
		t.Fatalf("initialize PostgreSQL marker through %s: %v", address, err)
	}
}

func assertPostgreSQLMarker(t *testing.T, address, want string) {
	t.Helper()
	got, err := postgreSQLQuery(address, "SELECT value FROM codock_t040")
	if err != nil {
		t.Fatalf("read PostgreSQL marker through %s: %v", address, err)
	}
	if got != want {
		t.Fatalf("PostgreSQL marker through %s = %q, want %q", address, got, want)
	}
}

func assertRedisCommand(t *testing.T, address, want string, arguments ...string) {
	t.Helper()
	got, err := redisCommand(address, arguments...)
	if err != nil {
		t.Fatalf("Redis %v through %s: %v", arguments, address, err)
	}
	if got != want {
		t.Fatalf("Redis %v through %s = %q, want %q", arguments, address, got, want)
	}
}

func isClosedNetworkError(err error) bool {
	return errors.Is(err, net.ErrClosed)
}

func readTCPLineWithin(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	result := make(chan struct {
		line string
		err  error
	}, 1)
	go func() {
		line, err := reader.ReadString('\n')
		result <- struct {
			line string
			err  error
		}{line: line, err: err}
	}()
	outcome := receiveTCPWithin(t, result)
	if outcome.err != nil {
		t.Fatalf("read line: %v", outcome.err)
	}
	return outcome.line
}

func receiveTCPWithin[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for TCP test result")
		var zero T
		return zero
	}
}
