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
	EnrolledUID    int
	OwnerUID       func(string, os.FileInfo) (int, error)
	PeerUID        func(net.Conn) (int, error)
}

type Client struct {
	socketPath     string
	installationID string
	timeout        time.Duration
	enrolledUID    int
	peerUID        func(net.Conn) (int, error)
	httpClient     *http.Client
	transport      *http.Transport
}

func Dial(ctx context.Context, options ClientOptions) (*Client, error) {
	if ctx == nil {
		return nil, errors.New("host-helper dial context is required")
	}
	if !filepath.IsAbs(options.SocketPath) || filepath.Clean(options.SocketPath) != options.SocketPath {
		return nil, errors.New("host-helper socket path must be clean and absolute")
	}
	if !installationIDPattern.MatchString(options.InstallationID) || strings.TrimSpace(options.InstallationID) != options.InstallationID {
		return nil, errors.New("host-helper installation ID is invalid")
	}
	parent := filepath.Dir(options.SocketPath)
	if err := validateSecureDirectory(parent, options.OwnerUID); err != nil {
		return nil, fmt.Errorf("validate host-helper socket parent: %w", err)
	}
	info, err := os.Lstat(options.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("inspect host-helper socket: %w", err)
	}
	enrolledUID := options.EnrolledUID
	if enrolledUID == 0 && os.Geteuid() != 0 {
		enrolledUID = os.Geteuid()
	}
	owner, ownerErr := pathOwnerUID(options.SocketPath, info, options.OwnerUID)
	if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 || ownerErr != nil || owner != enrolledUID {
		return nil, errors.New("host-helper socket must be an enrolled-user-owned 0600 Unix socket")
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	peerIdentity := options.PeerUID
	if peerIdentity == nil {
		peerIdentity = peerUID
	}
	client := &Client{
		socketPath:     options.SocketPath,
		installationID: options.InstallationID,
		timeout:        timeout,
		enrolledUID:    enrolledUID,
		peerUID:        peerIdentity,
	}
	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return client.dialContext(ctx)
		},
	}
	client.httpClient = &http.Client{Transport: transport, Timeout: timeout}
	client.transport = transport
	connection, err := client.dialContext(ctx)
	if err != nil {
		client.Close()
		return nil, err
	}
	if err := connection.Close(); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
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
	if response.Generation != generation || (response.Status != UninstallStatusRemoved && response.Status != UninstallStatusResidual) ||
		(response.ReceiptRemoved && (response.Status != UninstallStatusRemoved || len(response.Conflicts) != 0)) ||
		(response.Status == UninstallStatusResidual && len(response.Conflicts) == 0) {
		return UninstallResult{}, errors.New("host-helper uninstall response is invalid")
	}
	return response, nil
}

func (client *Client) InspectInstallation(ctx context.Context) (InstallationInspection, error) {
	if client == nil {
		return InstallationInspection{}, errors.New("host-helper client is not connected")
	}
	var inspection InstallationInspection
	path := "/v1/installations/" + client.installationID
	if err := client.doJSONMethod(ctx, http.MethodGet, path, nil, &inspection); err != nil {
		return InstallationInspection{}, err
	}
	_, cidrErr := parseEnrollmentCIDR(inspection.LoopbackCIDR)
	if inspection.ProtocolVersion != ProtocolVersion || inspection.AuthorizedUID != client.enrolledUID || cidrErr != nil || strings.TrimSpace(inspection.HelperVersion) == "" ||
		(inspection.InstallMode != InstallModeRelease && inspection.InstallMode != InstallModeSourceDevelopment) || inspection.CurrentGenerations.Hosts < 0 || inspection.CurrentGenerations.Loopback < 0 {
		return InstallationInspection{}, errors.New("host-helper installation inspection is invalid")
	}
	return inspection, nil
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
	connection, err := client.dialContext(ctx)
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
	return client.doJSONMethod(ctx, http.MethodPost, path, requestBody, responseBody)
}

func (client *Client) doJSONMethod(ctx context.Context, method, path string, requestBody, responseBody any) error {
	if client == nil || client.httpClient == nil {
		return errors.New("host-helper client is not connected")
	}
	var body bytes.Buffer
	var reader io.Reader
	if requestBody != nil {
		if err := json.NewEncoder(&body).Encode(requestBody); err != nil {
			return err
		}
		reader = &body
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://codock"+path, reader)
	if err != nil {
		return err
	}
	if requestBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}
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

func (client *Client) dialContext(ctx context.Context) (net.Conn, error) {
	connection, err := (&net.Dialer{Timeout: client.timeout}).DialContext(ctx, "unix", client.socketPath)
	if err != nil {
		return nil, err
	}
	uid, err := client.peerUID(connection)
	if err != nil {
		_ = connection.Close()
		return nil, fmt.Errorf("authenticate host-helper server peer: %w", err)
	}
	if uid != 0 {
		_ = connection.Close()
		return nil, errors.New("host-helper server peer is not root")
	}
	return connection, nil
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
