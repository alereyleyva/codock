package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
)

const (
	alphaHost = "alpha.codock.test"
	betaHost  = "beta.codock.test"
)

type signal struct {
	channel chan struct{}
	once    sync.Once
}

func newSignal() *signal {
	return &signal{channel: make(chan struct{})}
}

func (s *signal) send() {
	s.once.Do(func() { close(s.channel) })
}

type backendSignals struct {
	responseRelease *signal
	requestStarted  *signal
	sseRelease      *signal
	liveRelease     *signal
}

func newBackendSignals(t *testing.T) *backendSignals {
	t.Helper()
	signals := &backendSignals{
		responseRelease: newSignal(),
		requestStarted:  newSignal(),
		sseRelease:      newSignal(),
		liveRelease:     newSignal(),
	}
	t.Cleanup(func() {
		signals.responseRelease.send()
		signals.requestStarted.send()
		signals.sseRelease.send()
		signals.liveRelease.send()
	})
	return signals
}

func TestHTTPGatewaySpike(t *testing.T) {
	signals := newBackendSignals(t)
	firstBackend := httptest.NewServer(spikeBackend("first", signals))
	t.Cleanup(firstBackend.Close)
	secondBackend := httptest.NewServer(spikeBackend("second", newBackendSignals(t)))
	t.Cleanup(secondBackend.Close)

	gatewayAddress := unusedLoopbackAddress(t)
	loadGateway(t, gatewayAddress, upstreamAddress(t, firstBackend.URL), upstreamAddress(t, secondBackend.URL))
	t.Cleanup(func() {
		if err := caddy.Stop(); err != nil {
			t.Errorf("stop Caddy: %v", err)
		}
	})

	client := &http.Client{
		Transport: &http.Transport{DisableCompression: true},
		Timeout:   10 * time.Second,
	}
	t.Cleanup(client.CloseIdleConnections)

	t.Run("exact host routing", func(t *testing.T) {
		assertGatewayBody(t, client, gatewayAddress, alphaHost, "/", http.StatusOK, "first")
		assertGatewayBody(t, client, gatewayAddress, strings.ToUpper(alphaHost)+":"+gatewayPort(t, gatewayAddress), "/", http.StatusOK, "first")
		assertGatewayBody(t, client, gatewayAddress, betaHost, "/", http.StatusOK, "second")
		assertGatewayBody(t, client, gatewayAddress, alphaHost+".invalid", "/", http.StatusNotFound, "unmatched host")
	})

	t.Run("response streaming", func(t *testing.T) {
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/response-stream", nil)
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusOK)
		}
		reader := bufio.NewReader(response.Body)
		if line := readLineWithin(t, reader); line != "first-response\n" {
			t.Fatalf("first streamed line = %q", line)
		}
		signals.responseRelease.send()
		if line := readLineWithin(t, reader); line != "second-response\n" {
			t.Fatalf("second streamed line = %q", line)
		}
	})

	t.Run("request streaming", func(t *testing.T) {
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
			response, requestErr := client.Do(request)
			result <- requestResult{response: response, err: requestErr}
		}()

		writeResult := make(chan error, 1)
		go func() {
			_, writeErr := bodyWriter.Write([]byte("first"))
			writeResult <- writeErr
		}()
		if err := receiveWithin(t, writeResult); err != nil {
			t.Fatalf("write first request chunk: %v", err)
		}
		waitForSignal(t, signals.requestStarted.channel)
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
	})

	t.Run("server sent events", func(t *testing.T) {
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/sse", nil)
		defer response.Body.Close()
		if contentType := response.Header.Get("Content-Type"); contentType != "text/event-stream" {
			t.Fatalf("Content-Type = %q, want text/event-stream", contentType)
		}
		reader := bufio.NewReader(response.Body)
		if event := readSSEEventWithin(t, reader); event != "data: first-event\n\n" {
			t.Fatalf("first event = %q", event)
		}
		signals.sseRelease.send()
		if event := readSSEEventWithin(t, reader); event != "data: second-event\n\n" {
			t.Fatalf("second event = %q", event)
		}
	})

	t.Run("websocket", func(t *testing.T) {
		connection, reader := openWebSocket(t, gatewayAddress, alphaHost, "/websocket")
		defer connection.Close()
		if err := writeWebSocketFrame(connection, []byte("gateway-websocket"), true); err != nil {
			t.Fatalf("write WebSocket frame: %v", err)
		}
		payload, err := readWebSocketFrame(reader)
		if err != nil {
			t.Fatalf("read WebSocket frame: %v", err)
		}
		if string(payload) != "gateway-websocket" {
			t.Fatalf("WebSocket payload = %q", payload)
		}
	})

	t.Run("large upload", func(t *testing.T) {
		payload := bytes.Repeat([]byte("codock-large-upload-"), 400_000)
		digest := sha256.Sum256(payload)
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodPost, "/large-upload", bytes.NewReader(payload))
		defer response.Body.Close()
		want := fmt.Sprintf("%d:%x", len(payload), digest)
		if body := readBody(t, response.Body); body != want {
			t.Fatalf("large upload result = %q, want %q", body, want)
		}
	})

	t.Run("live route replacement", func(t *testing.T) {
		response := gatewayRequest(t, client, gatewayAddress, alphaHost, http.MethodGet, "/live-stream", nil)
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		if line := readLineWithin(t, reader); line != "first-live\n" {
			t.Fatalf("first live line = %q", line)
		}

		loadGateway(t, gatewayAddress, upstreamAddress(t, secondBackend.URL), upstreamAddress(t, secondBackend.URL))
		replacementClient := &http.Client{
			Transport: &http.Transport{DisableKeepAlives: true},
			Timeout:   5 * time.Second,
		}
		defer replacementClient.CloseIdleConnections()
		assertGatewayBody(t, replacementClient, gatewayAddress, alphaHost, "/", http.StatusOK, "second")

		signals.liveRelease.send()
		if line := readLineWithin(t, reader); line != "first-live-complete\n" {
			t.Fatalf("existing stream after replacement = %q", line)
		}
	})
}

func spikeBackend(identity string, signals *backendSignals) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/response-stream":
			streamLines(response, signals.responseRelease.channel, "first-response\n", "second-response\n")
		case "/request-stream":
			firstChunk := make([]byte, len("first"))
			if _, err := io.ReadFull(request.Body, firstChunk); err != nil {
				http.Error(response, err.Error(), http.StatusBadRequest)
				return
			}
			signals.requestStarted.send()
			rest, err := io.ReadAll(request.Body)
			if err != nil {
				http.Error(response, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = response.Write(append(firstChunk, rest...))
		case "/sse":
			response.Header().Set("Content-Type", "text/event-stream")
			streamLines(response, signals.sseRelease.channel, "data: first-event\n\n", "data: second-event\n\n")
		case "/websocket":
			serveWebSocket(response, request)
		case "/large-upload":
			hasher := sha256.New()
			size, err := io.Copy(hasher, request.Body)
			if err != nil {
				http.Error(response, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintf(response, "%d:%x", size, hasher.Sum(nil))
		case "/live-stream":
			streamLines(response, signals.liveRelease.channel, identity+"-live\n", identity+"-live-complete\n")
		default:
			_, _ = io.WriteString(response, identity)
		}
	})
}

func streamLines(response http.ResponseWriter, release <-chan struct{}, first, second string) {
	flusher, ok := response.(http.Flusher)
	if !ok {
		http.Error(response, "response flushing unavailable", http.StatusInternalServerError)
		return
	}
	_, _ = io.WriteString(response, first)
	flusher.Flush()
	<-release
	_, _ = io.WriteString(response, second)
	flusher.Flush()
}

func loadGateway(t *testing.T, gatewayAddress, alphaUpstream, betaUpstream string) {
	t.Helper()
	persistConfig := false
	routes := caddyhttp.RouteList{
		proxyRoute(alphaHost, alphaUpstream),
		proxyRoute(betaHost, betaUpstream),
		{
			HandlersRaw: []json.RawMessage{caddyconfig.JSONModuleObject(
				caddyhttp.StaticResponse{StatusCode: "404", Body: "unmatched host"},
				"handler",
				"static_response",
				nil,
			)},
			Terminal: true,
		},
	}
	httpApp := caddyhttp.App{
		GracePeriod: caddy.Duration(5 * time.Second),
		Servers: map[string]*caddyhttp.Server{
			"gateway": {
				Listen:    []string{gatewayAddress},
				Protocols: []string{"h1"},
				Routes:    routes,
				AutoHTTPS: &caddyhttp.AutoHTTPSConfig{Disabled: true},
			},
		},
	}
	config := &caddy.Config{
		Admin: &caddy.AdminConfig{
			Disabled: true,
			Config:   &caddy.ConfigSettings{Persist: &persistConfig},
		},
		AppsRaw: caddy.ModuleMap{
			"http": caddyconfig.JSON(httpApp, nil),
		},
	}
	if err := caddy.Run(config); err != nil {
		t.Fatalf("load embedded Caddy gateway: %v", err)
	}
}

func proxyRoute(host, upstream string) caddyhttp.Route {
	handler := reverseproxy.Handler{
		Upstreams:     reverseproxy.UpstreamPool{&reverseproxy.Upstream{Dial: upstream}},
		FlushInterval: caddy.Duration(-1),
	}
	return caddyhttp.Route{
		MatcherSetsRaw: caddyhttp.RawMatcherSets{{
			"host": caddyconfig.JSON(caddyhttp.MatchHost{host}, nil),
		}},
		HandlersRaw: []json.RawMessage{caddyconfig.JSONModuleObject(handler, "handler", "reverse_proxy", nil)},
		Terminal:    true,
	}
}

func unusedLoopbackAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("acquire unprivileged loopback port: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("release loopback port reservation: %v", err)
	}
	port, err := strconv.Atoi(gatewayPort(t, address))
	if err != nil {
		t.Fatalf("parse gateway port: %v", err)
	}
	if port < 1024 {
		t.Fatalf("gateway port %d is privileged", port)
	}
	return address
}

func upstreamAddress(t *testing.T, rawURL string) string {
	t.Helper()
	return strings.TrimPrefix(rawURL, "http://")
}

func gatewayPort(t *testing.T, address string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatalf("split gateway address %q: %v", address, err)
	}
	return port
}

func gatewayRequest(t *testing.T, client *http.Client, address, host, method, path string, body io.Reader) *http.Response {
	t.Helper()
	request, err := http.NewRequestWithContext(context.Background(), method, "http://"+address+path, body)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = host
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s through gateway: %v", method, path, err)
	}
	return response
}

func assertGatewayBody(t *testing.T, client *http.Client, address, host, path string, status int, want string) {
	t.Helper()
	response := gatewayRequest(t, client, address, host, http.MethodGet, path, nil)
	defer response.Body.Close()
	body := readBody(t, response.Body)
	if response.StatusCode != status || body != want {
		t.Fatalf("host %q returned status %d body %q, want status %d body %q", host, response.StatusCode, body, status, want)
	}
}

func readBody(t *testing.T, reader io.Reader) string {
	t.Helper()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func readLineWithin(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	type result struct {
		line string
		err  error
	}
	results := make(chan result, 1)
	go func() {
		line, err := reader.ReadString('\n')
		results <- result{line: line, err: err}
	}()
	readResult := receiveWithin(t, results)
	if readResult.err != nil {
		t.Fatalf("read streamed line: %v", readResult.err)
	}
	return readResult.line
}

func readSSEEventWithin(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	var event strings.Builder
	for {
		line := readLineWithin(t, reader)
		event.WriteString(line)
		if line == "\n" {
			return event.String()
		}
	}
}

func receiveWithin[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for gateway capability")
		var zero T
		return zero
	}
}

func waitForSignal(t *testing.T, channel <-chan struct{}) {
	t.Helper()
	receiveWithin(t, channel)
}

func serveWebSocket(response http.ResponseWriter, request *http.Request) {
	if !strings.EqualFold(request.Header.Get("Upgrade"), "websocket") {
		http.Error(response, "WebSocket upgrade required", http.StatusBadRequest)
		return
	}
	hijacker, ok := response.(http.Hijacker)
	if !ok {
		http.Error(response, "connection hijacking unavailable", http.StatusInternalServerError)
		return
	}
	connection, readWriter, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer connection.Close()
	_, _ = fmt.Fprintf(readWriter, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", websocketAccept(request.Header.Get("Sec-WebSocket-Key")))
	if err := readWriter.Flush(); err != nil {
		return
	}
	payload, err := readWebSocketFrame(readWriter.Reader)
	if err != nil {
		return
	}
	_ = writeWebSocketFrame(connection, payload, false)
}

func openWebSocket(t *testing.T, address, host, path string) (net.Conn, *bufio.Reader) {
	t.Helper()
	connection, err := net.DialTimeout("tcp4", address, 3*time.Second)
	if err != nil {
		t.Fatalf("dial gateway WebSocket: %v", err)
	}
	if err := connection.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		connection.Close()
		t.Fatalf("set WebSocket deadline: %v", err)
	}
	key := base64.StdEncoding.EncodeToString([]byte("codock-spike-key"))
	if _, err := fmt.Fprintf(connection, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n", path, host, key); err != nil {
		connection.Close()
		t.Fatalf("write WebSocket upgrade: %v", err)
	}
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		connection.Close()
		t.Fatalf("read WebSocket upgrade: %v", err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		connection.Close()
		t.Fatalf("WebSocket status = %d, want %d", response.StatusCode, http.StatusSwitchingProtocols)
	}
	if accept := response.Header.Get("Sec-WebSocket-Accept"); accept != websocketAccept(key) {
		connection.Close()
		t.Fatalf("Sec-WebSocket-Accept = %q", accept)
	}
	return connection, reader
}

func websocketAccept(key string) string {
	digest := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(digest[:])
}

func writeWebSocketFrame(writer io.Writer, payload []byte, masked bool) error {
	if len(payload) > 125 {
		return fmt.Errorf("payload length %d exceeds spike frame limit", len(payload))
	}
	header := []byte{0x81, byte(len(payload))}
	if masked {
		header[1] |= 0x80
		mask := []byte{0x21, 0x43, 0x65, 0x87}
		header = append(header, mask...)
		payload = bytes.Clone(payload)
		for index := range payload {
			payload[index] ^= mask[index%len(mask)]
		}
	}
	if _, err := writer.Write(header); err != nil {
		return err
	}
	_, err := writer.Write(payload)
	return err
}

func readWebSocketFrame(reader io.Reader) ([]byte, error) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(reader, header); err != nil {
		return nil, err
	}
	if header[0]&0x0f != 1 {
		return nil, fmt.Errorf("opcode = %d, want text", header[0]&0x0f)
	}
	length := uint64(header[1] & 0x7f)
	switch length {
	case 126:
		encodedLength := make([]byte, 2)
		if _, err := io.ReadFull(reader, encodedLength); err != nil {
			return nil, err
		}
		length = uint64(binary.BigEndian.Uint16(encodedLength))
	case 127:
		encodedLength := make([]byte, 8)
		if _, err := io.ReadFull(reader, encodedLength); err != nil {
			return nil, err
		}
		length = binary.BigEndian.Uint64(encodedLength)
	}
	if length > 1<<20 {
		return nil, fmt.Errorf("frame length %d exceeds spike limit", length)
	}
	var mask []byte
	if header[1]&0x80 != 0 {
		mask = make([]byte, 4)
		if _, err := io.ReadFull(reader, mask); err != nil {
			return nil, err
		}
	}
	payload := make([]byte, int(length))
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, err
	}
	for index := range payload {
		if len(mask) > 0 {
			payload[index] ^= mask[index%len(mask)]
		}
	}
	return payload, nil
}
