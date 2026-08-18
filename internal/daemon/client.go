package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/platform"
)

type ClientOptions struct {
	SocketPath string
	UID        int
	BuildInfo  app.BuildInfo
	Timeout    time.Duration
}

type Client struct {
	httpClient *http.Client
	transport  *http.Transport
	info       HandshakeResponse
}

func Dial(ctx context.Context, options ClientOptions) (*Client, error) {
	if options.UID == 0 && os.Getuid() != 0 {
		options.UID = os.Getuid()
	}
	if options.SocketPath == "" {
		paths, err := platform.Current()
		if err != nil {
			return nil, err
		}
		options.SocketPath = paths.DaemonSocket
	}
	if options.BuildInfo.ProtocolMin == 0 {
		options.BuildInfo = app.CurrentBuildInfo()
	}
	if err := validateClientOptions(options); err != nil {
		return nil, err
	}
	if err := validateDiscoveredSocket(options.SocketPath, options.UID); err != nil {
		return nil, err
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = DefaultReadTimeout
	}
	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", options.SocketPath)
		},
	}
	client := &Client{
		httpClient: &http.Client{Transport: transport, Timeout: timeout},
		transport:  transport,
	}
	handshake := HandshakeRequest{
		CLIVersion:  options.BuildInfo.Version,
		ProtocolMin: options.BuildInfo.ProtocolMin,
		ProtocolMax: options.BuildInfo.ProtocolMax,
	}
	response, err := client.doJSON(ctx, http.MethodPost, "/daemon/info", handshake)
	if err != nil {
		client.Close()
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var envelope ErrorEnvelope
		if err := DecodeStrict(response.Body, &envelope); err != nil {
			client.Close()
			return nil, fmt.Errorf("daemon handshake failed with status %d", response.StatusCode)
		}
		client.Close()
		return nil, &envelope.Error
	}
	if err := DecodeStrict(response.Body, &client.info); err != nil {
		client.Close()
		return nil, fmt.Errorf("decode daemon handshake: %w", err)
	}
	if client.info.SelectedProtocol < options.BuildInfo.ProtocolMin || client.info.SelectedProtocol > options.BuildInfo.ProtocolMax || client.info.SelectedProtocol < client.info.ProtocolMin || client.info.SelectedProtocol > client.info.ProtocolMax {
		client.Close()
		return nil, errors.New("daemon selected an invalid protocol version")
	}
	return client, nil
}

func (client *Client) SelectedProtocol() int {
	if client == nil {
		return 0
	}
	return client.info.SelectedProtocol
}

func (client *Client) Info() HandshakeResponse {
	if client == nil {
		return HandshakeResponse{}
	}
	return client.info
}

func (client *Client) Close() {
	if client != nil && client.transport != nil {
		client.transport.CloseIdleConnections()
	}
}

func (client *Client) Do(ctx context.Context, method, path string, requestBody, responseBody any) error {
	if client == nil || client.httpClient == nil || client.info.SelectedProtocol <= 0 {
		return errors.New("daemon client is not connected")
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return errors.New("daemon request path must start with one slash")
	}
	versionedPath := "/v" + strconv.Itoa(client.info.SelectedProtocol) + path
	response, err := client.doJSON(ctx, method, versionedPath, requestBody)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var envelope ErrorEnvelope
		if err := DecodeStrict(response.Body, &envelope); err != nil {
			return fmt.Errorf("daemon request failed with status %d", response.StatusCode)
		}
		return &envelope.Error
	}
	if responseBody == nil || response.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := DecodeStrict(response.Body, responseBody); err != nil {
		return fmt.Errorf("decode daemon response: %w", err)
	}
	return nil
}

func (client *Client) doJSON(ctx context.Context, method, path string, value any) (*http.Response, error) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(value); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://codock"+path, &body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	return client.httpClient.Do(request)
}

func validateClientOptions(options ClientOptions) error {
	if options.UID < 0 {
		return errors.New("daemon owner UID must not be negative")
	}
	if !filepath.IsAbs(options.SocketPath) || filepath.Clean(options.SocketPath) != options.SocketPath {
		return errors.New("daemon socket path must be clean and absolute")
	}
	if strings.TrimSpace(options.BuildInfo.Version) == "" || options.BuildInfo.ProtocolMin <= 0 || options.BuildInfo.ProtocolMax < options.BuildInfo.ProtocolMin {
		return errors.New("CLI version or protocol range is invalid")
	}
	return nil
}

func validateDiscoveredSocket(socketPath string, uid int) error {
	if err := validateRuntimeDirectory(filepath.Dir(socketPath), uid); err != nil {
		return err
	}
	info, err := os.Lstat(socketPath)
	if err != nil {
		return fmt.Errorf("inspect daemon socket: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 {
		return errors.New("daemon socket path is not a Unix socket")
	}
	if info.Mode().Perm() != platform.PrivateFileMode {
		return fmt.Errorf("daemon socket mode is %#o, want %#o", info.Mode().Perm(), platform.PrivateFileMode)
	}
	return validateFileOwner("daemon socket", info, uid)
}
