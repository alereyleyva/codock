package hosthelper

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
	"strings"
	"syscall"
	"time"
)

type ClientOptions struct {
	SocketPath     string
	InstallationID string
	Timeout        time.Duration
}

type Client struct {
	socketPath     string
	installationID string
	timeout        time.Duration
	httpClient     *http.Client
	transport      *http.Transport
}

func Dial(_ context.Context, options ClientOptions) (*Client, error) {
	if !filepath.IsAbs(options.SocketPath) || filepath.Clean(options.SocketPath) != options.SocketPath {
		return nil, errors.New("host-helper socket path must be clean and absolute")
	}
	if options.InstallationID == "" || strings.TrimSpace(options.InstallationID) != options.InstallationID {
		return nil, errors.New("host-helper installation ID is invalid")
	}
	info, err := os.Lstat(options.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("inspect host-helper socket: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("host-helper socket path is not a Unix socket")
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", options.SocketPath)
		},
	}
	return &Client{
		socketPath:     options.SocketPath,
		installationID: options.InstallationID,
		timeout:        timeout,
		httpClient:     &http.Client{Transport: transport, Timeout: timeout},
		transport:      transport,
	}, nil
}

func (client *Client) Close() {
	if client != nil && client.transport != nil {
		client.transport.CloseIdleConnections()
	}
}

func (client *Client) ReconcileHosts(ctx context.Context, request HostsRequest) (ReconcileResponse, error) {
	if err := client.validateInstallationID(request.InstallationID); err != nil {
		return ReconcileResponse{}, err
	}
	var response ReconcileResponse
	if err := client.doJSON(ctx, "/v1/hosts/reconcile", request, &response); err != nil {
		return ReconcileResponse{}, err
	}
	if err := validateReconcileResponse(response, request.Generation); err != nil {
		return ReconcileResponse{}, err
	}
	return response, nil
}

func (client *Client) ReconcileLoopback(ctx context.Context, request LoopbackRequest) (ReconcileResponse, error) {
	if err := client.validateInstallationID(request.InstallationID); err != nil {
		return ReconcileResponse{}, err
	}
	var response ReconcileResponse
	if err := client.doJSON(ctx, "/v1/loopback/reconcile", request, &response); err != nil {
		return ReconcileResponse{}, err
	}
	if err := validateReconcileResponse(response, request.Generation); err != nil {
		return ReconcileResponse{}, err
	}
	return response, nil
}

func (client *Client) Uninstall(ctx context.Context, generation int64) (UninstallResult, error) {
	if client == nil || generation < 0 {
		return UninstallResult{}, errors.New("host-helper uninstall request is invalid")
	}
	var response UninstallResult
	path := "/v1/installations/" + client.installationID + "/uninstall"
	if err := client.doJSON(ctx, path, UninstallRequest{Generation: generation}, &response); err != nil {
		return UninstallResult{}, err
	}
	return response, nil
}

func (client *Client) AcquireListener(ctx context.Context, request ListenerRequest) (net.Listener, ListenerResponse, error) {
	if client == nil {
		return nil, ListenerResponse{}, errors.New("host-helper client is not connected")
	}
	if err := client.validateInstallationID(request.InstallationID); err != nil {
		return nil, ListenerResponse{}, err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, ListenerResponse{}, err
	}
	connection, err := (&net.Dialer{Timeout: client.timeout}).DialContext(ctx, "unix", client.socketPath)
	if err != nil {
		return nil, ListenerResponse{}, err
	}
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		_ = connection.Close()
		return nil, ListenerResponse{}, errors.New("host-helper client did not open a Unix connection")
	}
	defer unixConnection.Close()
	deadline := time.Now().Add(client.timeout)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	if err := unixConnection.SetDeadline(deadline); err != nil {
		return nil, ListenerResponse{}, err
	}
	requestBytes := fmt.Sprintf("POST /v1/listeners/acquire HTTP/1.1\r\nHost: codock\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(body))
	if _, err := unixConnection.Write(append([]byte(requestBytes), body...)); err != nil {
		return nil, ListenerResponse{}, err
	}

	var responseBytes []byte
	var controlBytes []byte
	for {
		data := make([]byte, 32*1024)
		control := make([]byte, 256)
		dataLength, controlLength, _, _, readErr := unixConnection.ReadMsgUnix(data, control)
		responseBytes = append(responseBytes, data[:dataLength]...)
		controlBytes = append(controlBytes, control[:controlLength]...)
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, ListenerResponse{}, readErr
		}
	}
	httpRequest, _ := http.NewRequest(http.MethodPost, "http://codock/v1/listeners/acquire", nil)
	httpResponse, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(responseBytes)), httpRequest)
	if err != nil {
		closeReceivedDescriptors(controlBytes)
		return nil, ListenerResponse{}, fmt.Errorf("decode host-helper listener response: %w", err)
	}
	defer httpResponse.Body.Close()
	if httpResponse.StatusCode < 200 || httpResponse.StatusCode >= 300 {
		closeReceivedDescriptors(controlBytes)
		var envelope ErrorEnvelope
		if err := decodeStrict(httpResponse.Body, &envelope); err != nil {
			return nil, ListenerResponse{}, fmt.Errorf("host-helper listener request failed with status %d", httpResponse.StatusCode)
		}
		return nil, ListenerResponse{}, &envelope.Error
	}
	var metadata ListenerResponse
	if err := decodeStrict(httpResponse.Body, &metadata); err != nil {
		closeReceivedDescriptors(controlBytes)
		return nil, ListenerResponse{}, err
	}
	if metadata.ListenerID != request.ListenerID || metadata.Address != request.Address || metadata.Port != request.Port || metadata.Transport != request.Transport || metadata.ReceiptID == "" {
		closeReceivedDescriptors(controlBytes)
		return nil, ListenerResponse{}, errors.New("host-helper listener metadata does not match the request")
	}
	descriptors, err := fileDescriptors(controlBytes)
	if err != nil {
		return nil, ListenerResponse{}, err
	}
	for _, descriptor := range descriptors[1:] {
		_ = syscall.Close(descriptor)
	}
	file := os.NewFile(uintptr(descriptors[0]), "codock-host-helper-listener")
	listener, err := net.FileListener(file)
	_ = file.Close()
	if err != nil {
		return nil, ListenerResponse{}, err
	}
	return listener, metadata, nil
}

func (client *Client) validateInstallationID(installationID string) error {
	if client == nil || installationID != client.installationID {
		return errors.New("host-helper request installation ID does not match the client")
	}
	return nil
}

func validateReconcileResponse(response ReconcileResponse, generation int64) error {
	if response.ReceiptID == "" || response.Generation != generation || !strings.HasPrefix(response.ContentDigest, "sha256:") {
		return errors.New("host-helper reconciliation response is invalid")
	}
	return nil
}

func (client *Client) doJSON(ctx context.Context, path string, requestBody, responseBody any) error {
	if client == nil || client.httpClient == nil {
		return errors.New("host-helper client is not connected")
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(requestBody); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://codock"+path, &body)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var envelope ErrorEnvelope
		if err := decodeStrict(response.Body, &envelope); err != nil {
			return fmt.Errorf("host-helper request failed with status %d", response.StatusCode)
		}
		return &envelope.Error
	}
	if err := decodeStrict(response.Body, responseBody); err != nil {
		return fmt.Errorf("decode host-helper response: %w", err)
	}
	return nil
}

func closeReceivedDescriptors(control []byte) {
	descriptors, err := fileDescriptors(control)
	if err != nil {
		return
	}
	for _, descriptor := range descriptors {
		_ = syscall.Close(descriptor)
	}
}
