package contract_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestDaemonHandshakeSelectsHighestOverlappingProtocol(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{
		BuildInfo:      app.BuildInfo{Version: "0.2.0", ProtocolMin: 2, ProtocolMax: 4},
		InstallationID: "01JINSTALLATION",
	})
	defer server.Close()

	response := postHandshake(t, socketPath, `{"cli_version":"0.1.0","protocol_min":1,"protocol_max":3}`)
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.StatusCode, http.StatusOK, readBody(t, response.Body))
	}
	if response.ProtoMajor != 1 || response.ProtoMinor != 1 {
		t.Fatalf("protocol = %s, want HTTP/1.1", response.Proto)
	}
	var info daemon.HandshakeResponse
	decodeResponse(t, response.Body, &info)
	if info.DaemonVersion != "0.2.0" || info.ProtocolMin != 2 || info.ProtocolMax != 4 || info.SelectedProtocol != 3 || info.InstallationID != "01JINSTALLATION" {
		t.Fatalf("handshake response = %+v", info)
	}
}

func TestDaemonHandshakeRejectsNonOverlappingProtocol(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{
		BuildInfo:      app.BuildInfo{Version: "0.2.0", ProtocolMin: 2, ProtocolMax: 4},
		InstallationID: "01JINSTALLATION",
	})
	defer server.Close()

	response := postHandshake(t, socketPath, `{"cli_version":"0.1.0","protocol_min":5,"protocol_max":6}`)
	defer response.Body.Close()

	assertProblem(t, response, http.StatusConflict, "incompatible_protocol")
}

func TestDaemonHandshakeRejectsUnknownFieldsAndTrailingJSON(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "unknown field", body: `{"cli_version":"0.1.0","protocol_min":1,"protocol_max":1,"token":"secret"}`},
		{name: "trailing JSON", body: `{"cli_version":"0.1.0","protocol_min":1,"protocol_max":1} {"extra":true}`},
	}

	server, socketPath := startDaemon(t, daemon.ServerOptions{})
	defer server.Close()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := postHandshake(t, socketPath, test.body)
			defer response.Body.Close()
			assertProblem(t, response, http.StatusBadRequest, "invalid_argument")
		})
	}
}

func TestDaemonHandshakeEnforcesFixedBodyLimit(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{})
	defer server.Close()

	body := `{"cli_version":"` + strings.Repeat("x", int(daemon.MaxRequestBodyBytes)) + `","protocol_min":1,"protocol_max":1}`
	response := postHandshake(t, socketPath, body)
	defer response.Body.Close()

	assertProblem(t, response, http.StatusBadRequest, "invalid_argument")
}

func TestDaemonRejectsOversizedUnreadBody(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusNoContent)
	})})
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, "http://codock/v1/ignore", strings.NewReader(strings.Repeat("x", int(daemon.MaxRequestBodyBytes)+1)))
	if err != nil {
		t.Fatal(err)
	}
	response, err := unixHTTPClient(socketPath).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	assertProblem(t, response, http.StatusBadRequest, domain.ErrorCodeInvalidArgument)
}

func TestDaemonUsesErrorEnvelopeForWrongHandshakeMethod(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{})
	defer server.Close()

	request, err := http.NewRequest(http.MethodGet, "http://codock/daemon/info", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := unixHTTPClient(socketPath).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	assertProblem(t, response, http.StatusBadRequest, domain.ErrorCodeInvalidArgument)
}

func TestDaemonSocketUsesPrivateModeAndAuthorizesPeer(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{AuthorizedUID: os.Getuid()})
	defer server.Close()

	info, err := os.Lstat(socketPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v, want socket 0600", info.Mode())
	}

	response := postHandshake(t, socketPath, `{"cli_version":"0.1.0","protocol_min":1,"protocol_max":1}`)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authorized peer status = %d: %s", response.StatusCode, readBody(t, response.Body))
	}
}

func TestDaemonRejectsUnauthorizedPeerWhenCredentialsAreSupported(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("peer credentials are not implemented on this platform")
	}

	server, socketPath := startDaemon(t, daemon.ServerOptions{AuthorizedUID: os.Getuid() + 1})
	defer server.Close()

	response := postHandshake(t, socketPath, `{"cli_version":"0.1.0","protocol_min":1,"protocol_max":1}`)
	defer response.Body.Close()
	assertProblem(t, response, http.StatusUnauthorized, "unauthorized")
}

func TestDaemonReturnsSafeErrorEnvelopes(t *testing.T) {
	secret := "database password=hunter2"
	server, socketPath := startDaemon(t, daemon.ServerOptions{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(secret)
	})})
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, "http://codock/v1/fail", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	response, err := unixHTTPClient(socketPath).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body := readBody(t, response.Body)
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d: %s", response.StatusCode, http.StatusInternalServerError, body)
	}
	if strings.Contains(body, secret) || strings.Contains(body, "hunter2") {
		t.Fatalf("response exposed panic: %s", body)
	}
	var envelope daemon.ErrorEnvelope
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v: %s", err, body)
	}
	if envelope.Error.Code != domain.ErrorCodeInternal || envelope.Error.Message == "" || envelope.Error.Remediation == "" {
		t.Fatalf("error envelope = %+v", envelope)
	}
}

func TestDaemonReadTimeoutClosesIncompleteRequest(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{ReadTimeout: 50 * time.Millisecond})
	defer server.Close()

	connection := dialUnix(t, socketPath)
	defer connection.Close()
	if _, err := io.WriteString(connection, "POST /daemon/info HTTP/1.1\r\nHost: codock\r\nContent-Length: 100\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		t.Fatalf("read timeout response: %v", err)
	}
	defer response.Body.Close()
	assertProblem(t, response, http.StatusBadRequest, domain.ErrorCodeInvalidArgument)
}

func TestDaemonWriteTimeoutClosesSlowResponse(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{
		WriteTimeout: 50 * time.Millisecond,
		Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			time.Sleep(150 * time.Millisecond)
			_, _ = response.Write([]byte(`{"ok":true}`))
		}),
	})
	defer server.Close()

	request, err := http.NewRequest(http.MethodGet, "http://codock/v1/slow", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = unixHTTPClient(socketPath).Do(request)
	if err == nil {
		t.Fatal("slow response succeeded after write timeout")
	}
}

func TestDaemonIdleTimeoutClosesKeepAliveConnection(t *testing.T) {
	server, socketPath := startDaemon(t, daemon.ServerOptions{IdleTimeout: 50 * time.Millisecond})
	defer server.Close()

	connection := dialUnix(t, socketPath)
	defer connection.Close()
	request := "POST /daemon/info HTTP/1.1\r\nHost: codock\r\nContent-Length: 57\r\nContent-Type: application/json\r\n\r\n{\"cli_version\":\"0.1.0\",\"protocol_min\":1,\"protocol_max\":1}"
	if _, err := io.WriteString(connection, request); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	time.Sleep(150 * time.Millisecond)
	if err := connection.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(connection, request); err == nil {
		_, err = bufio.NewReader(connection).ReadByte()
		if err == nil {
			t.Fatal("idle connection accepted another request")
		}
	}
}

func TestDaemonClientNegotiatesAndRejectsUnsafeSocketDiscovery(t *testing.T) {
	requestedPath := make(chan string, 1)
	server, socketPath := startDaemon(t, daemon.ServerOptions{
		BuildInfo:      app.BuildInfo{Version: "0.2.0", ProtocolMin: 2, ProtocolMax: 4},
		InstallationID: "01JINSTALLATION",
		Handler: http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			requestedPath <- request.URL.Path
			response.WriteHeader(http.StatusNoContent)
		}),
	})
	defer server.Close()

	client, err := daemon.Dial(context.Background(), daemon.ClientOptions{
		SocketPath: socketPath,
		UID:        os.Getuid(),
		BuildInfo:  app.BuildInfo{Version: "0.1.0", ProtocolMin: 1, ProtocolMax: 3},
	})
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer client.Close()
	if client.SelectedProtocol() != 3 || client.Info().InstallationID != "01JINSTALLATION" {
		t.Fatalf("negotiated info = %+v", client.Info())
	}
	if err := client.Do(context.Background(), http.MethodPost, "/doctor", daemon.RequestIDRequest{RequestID: "01JREQUEST"}, nil); err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if path := <-requestedPath; path != "/v3/doctor" {
		t.Fatalf("request path = %q, want /v3/doctor", path)
	}

	unsafeParent := filepath.Join(t.TempDir(), "runtime")
	if err := os.Symlink(filepath.Dir(socketPath), unsafeParent); err != nil {
		t.Fatal(err)
	}
	_, err = daemon.Dial(context.Background(), daemon.ClientOptions{
		SocketPath: filepath.Join(unsafeParent, filepath.Base(socketPath)),
		UID:        os.Getuid(),
		BuildInfo:  app.CurrentBuildInfo(),
	})
	if err == nil {
		t.Fatal("Dial() followed a runtime directory symlink")
	}
}

func startDaemon(t *testing.T, options daemon.ServerOptions) (*daemon.Server, string) {
	t.Helper()
	runtimeDir, err := os.MkdirTemp("/tmp", "cd-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runtimeDir) })
	options.SocketPath = filepath.Join(runtimeDir, "codock.sock")
	if options.BuildInfo.ProtocolMin == 0 {
		options.BuildInfo = app.CurrentBuildInfo()
	}
	if options.InstallationID == "" {
		options.InstallationID = "01JINSTALLATION"
	}
	if options.AuthorizedUID == 0 && os.Getuid() != 0 {
		options.AuthorizedUID = os.Getuid()
	}
	server, err := daemon.NewServer(options)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	errChannel := make(chan error, 1)
	go func() { errChannel <- server.Serve() }()
	t.Cleanup(func() {
		_ = server.Close()
		select {
		case err := <-errChannel:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("Serve() error = %v", err)
			}
		case <-time.After(time.Second):
			t.Error("server did not stop")
		}
	})
	return server, options.SocketPath
}

func postHandshake(t *testing.T, socketPath, body string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, "http://codock/daemon/info", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := unixHTTPClient(socketPath).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func unixHTTPClient(socketPath string) *http.Client {
	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		},
	}
	return &http.Client{Transport: transport, Timeout: 2 * time.Second}
}

func dialUnix(t *testing.T, socketPath string) net.Conn {
	t.Helper()
	connection, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func assertProblem(t *testing.T, response *http.Response, status int, code domain.ErrorCode) {
	t.Helper()
	if response.StatusCode != status {
		t.Fatalf("status = %d, want %d: %s", response.StatusCode, status, readBody(t, response.Body))
	}
	var envelope daemon.ErrorEnvelope
	decodeResponse(t, response.Body, &envelope)
	if envelope.Error.Code != code || envelope.Error.Message == "" || envelope.Error.Remediation == "" {
		t.Fatalf("error = %+v, want code %q with safe guidance", envelope.Error, code)
	}
}

func decodeResponse(t *testing.T, body io.Reader, value any) {
	t.Helper()
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(value); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

func readBody(t *testing.T, body io.Reader) string {
	t.Helper()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s", data)
}
