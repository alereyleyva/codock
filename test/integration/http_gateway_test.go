package integration_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	httpgateway "github.com/alereyleyva/codock/internal/proxy/http"
)

func TestHTTPGateway(t *testing.T) {
	firstSignals := newBackendSignals(t)
	firstBackend := startGatewayBackend(t, "first", firstSignals)
	secondSignals := newBackendSignals(t)
	secondBackend := startGatewayBackend(t, "second", secondSignals)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("prebind HTTP gateway listener: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	ownedListener := &closeCountingListener{Listener: listener}
	gatewayAddress := listener.Addr().String()
	adminDirectory := filepath.Join(t.TempDir(), "runtime")
	if err := os.Mkdir(adminDirectory, 0o700); err != nil {
		t.Fatalf("create private admin directory: %v", err)
	}
	adminSocket := filepath.Join(adminDirectory, "caddy-admin.sock")
	gateway, err := httpgateway.StartWithListener(httpgateway.Options{
		AdminSocketPath: adminSocket,
		GracePeriod:     5 * time.Second,
	}, ownedListener)
	if err != nil {
		t.Fatalf("start HTTP gateway: %v", err)
	}
	secondListener, err := net.Listen("tcp4", gatewayAddress)
	if err == nil {
		_ = secondListener.Close()
		t.Fatal("prebound gateway address unexpectedly allowed a second bind")
	}
	storageInfo, err := os.Stat(filepath.Join(adminDirectory, "caddy-storage"))
	if err != nil || !storageInfo.IsDir() || storageInfo.Mode().Perm() != 0o700 {
		t.Fatalf("private Caddy storage = %v, %v, want directory 0700", storageInfo, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := gateway.Shutdown(ctx); err != nil {
			t.Errorf("shut down HTTP gateway: %v", err)
		}
	})

	routes := []httpgateway.Route{
		{Hostname: alphaHost, Upstream: backendAddress(t, firstBackend)},
		{Hostname: betaHost, Upstream: backendAddress(t, secondBackend)},
	}
	if err := gateway.Reconcile(context.Background(), routes); err != nil {
		t.Fatalf("reconcile HTTP routes: %v", err)
	}

	client := &http.Client{
		Transport: &http.Transport{DisableCompression: true},
		Timeout:   10 * time.Second,
	}
	t.Cleanup(client.CloseIdleConnections)

	t.Run("isolates exact hosts", func(t *testing.T) {
		assertGatewayBody(t, client, gatewayAddress, alphaHost, "/", http.StatusOK, "first")
		assertGatewayBody(t, client, gatewayAddress, strings.ToUpper(alphaHost)+":"+gatewayPort(t, gatewayAddress), "/", http.StatusOK, "first")
		assertGatewayBody(t, client, gatewayAddress, betaHost, "/", http.StatusOK, "second")
		assertGatewayBody(t, client, gatewayAddress, alphaHost+".invalid", "/", http.StatusNotFound, "unmatched host")
	})

	t.Run("streams long-lived traffic", func(t *testing.T) {
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/response-stream", nil)
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		if line := readLineWithin(t, reader); line != "first-response\n" {
			t.Fatalf("first streamed line = %q", line)
		}
		firstSignals.responseRelease.send()
		if line := readLineWithin(t, reader); line != "second-response\n" {
			t.Fatalf("second streamed line = %q", line)
		}

		bodyReader, bodyWriter := io.Pipe()
		request, err := http.NewRequest(http.MethodPost, "http://"+gatewayAddress+"/request-stream", bodyReader)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = alphaHost
		type requestResult struct {
			response *http.Response
			err      error
		}
		result := make(chan requestResult, 1)
		go func() {
			streamedResponse, requestErr := client.Do(request)
			result <- requestResult{response: streamedResponse, err: requestErr}
		}()
		if _, err := bodyWriter.Write([]byte("first")); err != nil {
			t.Fatalf("write first request chunk: %v", err)
		}
		waitForSignal(t, firstSignals.requestStarted.channel)
		if _, err := bodyWriter.Write([]byte("second")); err != nil {
			t.Fatalf("write second request chunk: %v", err)
		}
		if err := bodyWriter.Close(); err != nil {
			t.Fatalf("close request body: %v", err)
		}
		requestOutcome := receiveWithin(t, result)
		if requestOutcome.err != nil {
			t.Fatalf("stream request: %v", requestOutcome.err)
		}
		defer requestOutcome.response.Body.Close()
		if body := readBody(t, requestOutcome.response.Body); body != "firstsecond" {
			t.Fatalf("streamed request body = %q", body)
		}

		sseResponse := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/sse", nil)
		defer sseResponse.Body.Close()
		sseReader := bufio.NewReader(sseResponse.Body)
		if event := readSSEEventWithin(t, sseReader); event != "data: first-event\n\n" {
			t.Fatalf("first event = %q", event)
		}
		firstSignals.sseRelease.send()
		if event := readSSEEventWithin(t, sseReader); event != "data: second-event\n\n" {
			t.Fatalf("second event = %q", event)
		}

		connection, websocketReader := openWebSocket(t, gatewayAddress, alphaHost, "/websocket")
		defer connection.Close()
		if err := writeWebSocketFrame(connection, []byte("gateway-websocket"), true); err != nil {
			t.Fatalf("write WebSocket frame: %v", err)
		}
		payload, err := readWebSocketFrame(websocketReader)
		if err != nil {
			t.Fatalf("read WebSocket frame: %v", err)
		}
		if string(payload) != "gateway-websocket" {
			t.Fatalf("WebSocket payload = %q", payload)
		}
	})

	t.Run("replaces the exact route set without interrupting traffic", func(t *testing.T) {
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/live-stream", nil)
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		if line := readLineWithin(t, reader); line != "first-live\n" {
			t.Fatalf("first live line = %q", line)
		}

		if err := gateway.Reconcile(context.Background(), []httpgateway.Route{{
			Hostname: alphaHost,
			Upstream: backendAddress(t, secondBackend),
		}}); err != nil {
			t.Fatalf("replace HTTP routes: %v", err)
		}
		replacementClient := &http.Client{
			Transport: &http.Transport{DisableKeepAlives: true},
			Timeout:   5 * time.Second,
		}
		defer replacementClient.CloseIdleConnections()
		assertGatewayBody(t, replacementClient, gatewayAddress, alphaHost, "/", http.StatusOK, "second")
		assertGatewayBody(t, replacementClient, gatewayAddress, betaHost, "/", http.StatusNotFound, "unmatched host")

		firstSignals.liveRelease.send()
		if line := readLineWithin(t, reader); line != "first-live-complete\n" {
			t.Fatalf("existing stream after replacement = %q", line)
		}
	})

	t.Run("uses HTTP with private Unix administration", func(t *testing.T) {
		info, err := os.Lstat(adminSocket)
		if err != nil {
			t.Fatalf("inspect admin socket: %v", err)
		}
		if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
			t.Fatalf("admin socket mode = %v, want socket 0600", info.Mode())
		}

		config := readGatewayAdminConfig(t, adminSocket)
		if config.Admin.Listen != "unix/"+adminSocket+"|0600" {
			t.Fatalf("admin listen = %q, want private Unix socket", config.Admin.Listen)
		}
		listeners := config.Apps.HTTP.Servers.Gateway.Listen
		if len(listeners) != 1 || !strings.HasSuffix(listeners[0], "/"+gatewayAddress) || strings.Contains(listeners[0], "0.0.0.0") {
			t.Fatalf("gateway listeners = %q, want only transferred loopback listener", listeners)
		}
		if !config.Apps.HTTP.Servers.Gateway.AutomaticHTTPS.Disabled {
			t.Fatal("automatic HTTPS is enabled")
		}
		assertGatewayBody(t, client, gatewayAddress, "127.0.0.1", "/config/", http.StatusNotFound, "unmatched host")

		tlsConnection, err := tls.DialWithDialer(
			&net.Dialer{Timeout: time.Second},
			"tcp4",
			gatewayAddress,
			&tls.Config{MinVersion: tls.VersionTLS12, ServerName: alphaHost},
		)
		if err == nil {
			tlsConnection.Close()
			t.Fatal("gateway unexpectedly accepted HTTPS")
		}
	})

	t.Run("shuts down cleanly", func(t *testing.T) {
		if err := gateway.Reconcile(context.Background(), []httpgateway.Route{{
			Hostname: alphaHost,
			Upstream: backendAddress(t, secondBackend),
		}}); err != nil {
			t.Fatalf("prepare shutdown route: %v", err)
		}
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/live-stream", nil)
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		if line := readLineWithin(t, reader); line != "second-live\n" {
			t.Fatalf("first shutdown stream line = %q", line)
		}

		shutdownResult := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			shutdownResult <- gateway.Shutdown(ctx)
		}()
		waitForGatewayRefusal(t, gatewayAddress)
		select {
		case err := <-shutdownResult:
			t.Fatalf("shutdown returned before active traffic drained: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		secondSignals.liveRelease.send()
		if line := readLineWithin(t, reader); line != "second-live-complete\n" {
			t.Fatalf("stream during shutdown = %q", line)
		}
		if err := receiveWithin(t, shutdownResult); err != nil {
			t.Fatalf("shutdown HTTP gateway: %v", err)
		}
		if _, err := os.Lstat(adminSocket); !os.IsNotExist(err) {
			t.Fatalf("admin socket remains after shutdown: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := gateway.Shutdown(ctx); err != nil {
			t.Fatalf("second shutdown: %v", err)
		}
		if closeCalls := ownedListener.closeCalls.Load(); closeCalls != 1 {
			t.Fatalf("transferred listener close calls = %d, want 1", closeCalls)
		}
		reboundListener, err := net.Listen("tcp4", gatewayAddress)
		if err != nil {
			t.Fatalf("rebind gateway address after shutdown: %v", err)
		}
		if err := reboundListener.Close(); err != nil {
			t.Fatalf("close rebound gateway listener: %v", err)
		}
	})
}

func TestHTTPGatewayStartWithListenerClosesListenerOnFailure(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("prebind HTTP gateway listener: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	ownedListener := &closeCountingListener{Listener: listener, fileErr: errors.New("descriptor unavailable")}
	address := listener.Addr().String()
	adminDirectory := filepath.Join(t.TempDir(), "runtime")
	if err := os.Mkdir(adminDirectory, 0o700); err != nil {
		t.Fatalf("create private admin directory: %v", err)
	}
	adminSocket := filepath.Join(adminDirectory, "caddy-admin.sock")

	gateway, err := httpgateway.StartWithListener(httpgateway.Options{AdminSocketPath: adminSocket}, ownedListener)
	if err == nil {
		_ = gateway.Shutdown(context.Background())
		t.Fatal("StartWithListener() error = nil, want Caddy listener construction error")
	}
	if gateway != nil {
		t.Fatal("StartWithListener() gateway is non-nil after constructor failure")
	}
	if closeCalls := ownedListener.closeCalls.Load(); closeCalls != 1 {
		t.Fatalf("transferred listener close calls = %d, want 1", closeCalls)
	}
	if _, err := os.Lstat(adminSocket); !os.IsNotExist(err) {
		t.Fatalf("admin socket remains after constructor failure: %v", err)
	}
	reboundListener, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatalf("rebind gateway address after constructor failure: %v", err)
	}
	if err := reboundListener.Close(); err != nil {
		t.Fatalf("close rebound gateway listener: %v", err)
	}
}

type closeCountingListener struct {
	net.Listener
	closeCalls atomic.Int32
	fileErr    error
}

func (listener *closeCountingListener) Close() error {
	listener.closeCalls.Add(1)
	return listener.Listener.Close()
}

func (listener *closeCountingListener) File() (*os.File, error) {
	if listener.fileErr != nil {
		return nil, listener.fileErr
	}
	return listener.Listener.(*net.TCPListener).File()
}

type gatewayAdminConfig struct {
	Admin struct {
		Listen string `json:"listen"`
	} `json:"admin"`
	Apps struct {
		HTTP struct {
			Servers struct {
				Gateway struct {
					Listen         []string `json:"listen"`
					AutomaticHTTPS struct {
						Disabled bool `json:"disable"`
					} `json:"automatic_https"`
				} `json:"gateway"`
			} `json:"servers"`
		} `json:"http"`
	} `json:"apps"`
}

func startGatewayBackend(t *testing.T, identity string, signals *backendSignals) *http.Server {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for gateway backend: %v", err)
	}
	server := &http.Server{Addr: listener.Addr().String(), Handler: spikeBackend(identity, signals)}
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(func() {
		_ = server.Close()
	})
	return server
}

func backendAddress(t *testing.T, server *http.Server) netip.AddrPort {
	t.Helper()
	address, err := netip.ParseAddrPort(server.Addr)
	if err != nil {
		t.Fatalf("parse backend address: %v", err)
	}
	return address
}

func readGatewayAdminConfig(t *testing.T, socketPath string) gatewayAdminConfig {
	t.Helper()
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get("http://localhost/config/")
	if err != nil {
		t.Fatalf("read Caddy admin config: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Caddy admin status = %d", response.StatusCode)
	}
	var config gatewayAdminConfig
	if err := json.NewDecoder(response.Body).Decode(&config); err != nil {
		t.Fatalf("decode Caddy admin config: %v", err)
	}
	return config
}

func waitForGatewayRefusal(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		connection, err := net.DialTimeout("tcp4", address, 20*time.Millisecond)
		if err != nil {
			return
		}
		connection.Close()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("gateway continued accepting connections during shutdown")
}
