package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	stdhttp "net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

const (
	defaultGracePeriod         = 5 * time.Second
	requestTrackerID           = "codock-http-gateway"
	transferredListenerNetwork = "codock_http_gateway"
)

type Options struct {
	ListenAddress   string
	AdminSocketPath string
	StoragePath     string
	GracePeriod     time.Duration
}

type Gateway struct {
	options  Options
	client   *stdhttp.Client
	tracker  *requestTracker
	listener *ownedListener
	mu       sync.Mutex
	closed   bool
}

type ownedListener struct {
	net.Listener
	closeOnce sync.Once
	closeErr  error
}

type fileListener interface {
	File() (*os.File, error)
}

type requestTracker struct {
	mu       sync.Mutex
	active   int
	stopping bool
	idle     chan struct{}
}

type requestTrackingHandler struct {
	TrackerID string `json:"tracker_id"`
}

var gatewayOwner struct {
	sync.Mutex
	active *Gateway
}

var requestTrackers sync.Map

var transferredListeners sync.Map

func init() {
	caddy.RegisterModule(requestTrackingHandler{})
	caddy.RegisterNetwork(transferredListenerNetwork, provideTransferredListener)
}

func (requestTrackingHandler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID: "http.handlers.codock_request_tracker",
		New: func() caddy.Module {
			return new(requestTrackingHandler)
		},
	}
}

func (handler requestTrackingHandler) ServeHTTP(response stdhttp.ResponseWriter, request *stdhttp.Request, next caddyhttp.Handler) error {
	value, exists := requestTrackers.Load(handler.TrackerID)
	if !exists {
		return caddyhttp.Error(stdhttp.StatusServiceUnavailable, errors.New("HTTP gateway request tracker is unavailable"))
	}
	tracker := value.(*requestTracker)
	if !tracker.begin() {
		return caddyhttp.Error(stdhttp.StatusServiceUnavailable, errors.New("HTTP gateway is shutting down"))
	}
	defer tracker.finish()
	return next.ServeHTTP(response, request)
}

func Start(options Options) (*Gateway, error) {
	normalizedOptions, err := normalizeOptions(options)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", normalizedOptions.ListenAddress)
	if err != nil {
		return nil, fmt.Errorf("bind HTTP gateway listener: %w", err)
	}
	return StartWithListener(normalizedOptions, listener)
}

// StartWithListener takes ownership of listener and closes it on constructor failure or during Shutdown.
func StartWithListener(options Options, listener net.Listener) (_ *Gateway, err error) {
	if listener == nil {
		return nil, errors.New("HTTP gateway listener is required")
	}
	owned := &ownedListener{Listener: listener}
	defer func() {
		if err != nil {
			if closeErr := owned.close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close HTTP gateway listener after constructor failure: %w", closeErr))
			}
		}
	}()

	normalizedOptions, err := normalizeListenerOptions(options, listener)
	if err != nil {
		return nil, err
	}
	return startWithListener(normalizedOptions, owned)
}

func startWithListener(normalizedOptions Options, listener *ownedListener) (*Gateway, error) {
	gatewayOwner.Lock()
	defer gatewayOwner.Unlock()
	if gatewayOwner.active != nil {
		return nil, errors.New("an HTTP gateway is already running")
	}
	if err := prepareAdminSocket(normalizedOptions.AdminSocketPath); err != nil {
		return nil, err
	}
	if err := os.Mkdir(normalizedOptions.StoragePath, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("create private Caddy storage: %w", err)
	}
	storageInfo, err := os.Lstat(normalizedOptions.StoragePath)
	if err != nil || !storageInfo.IsDir() || storageInfo.Mode().Perm() != 0o700 {
		return nil, errors.New("Caddy storage must be a private directory with mode 0700")
	}

	tracker := newRequestTracker()
	gateway := &Gateway{
		options:  normalizedOptions,
		client:   adminClient(normalizedOptions.AdminSocketPath),
		tracker:  tracker,
		listener: listener,
	}
	if _, loaded := transferredListeners.LoadOrStore(normalizedOptions.ListenAddress, listener); loaded {
		return nil, errors.New("HTTP gateway listener is already registered")
	}
	requestTrackers.Store(requestTrackerID, tracker)
	if err := caddy.Run(gatewayConfig(normalizedOptions, nil, true, requestTrackerID)); err != nil {
		requestTrackers.Delete(requestTrackerID)
		_ = caddy.Stop()
		transferredListeners.CompareAndDelete(normalizedOptions.ListenAddress, listener)
		_ = os.Remove(normalizedOptions.AdminSocketPath)
		return nil, fmt.Errorf("start embedded Caddy gateway: %w", err)
	}
	gatewayOwner.active = gateway
	return gateway, nil
}

func (gateway *Gateway) Reconcile(ctx context.Context, routes []Route) error {
	if gateway == nil {
		return errors.New("HTTP gateway is nil")
	}
	normalizedRoutes, err := normalizeRoutes(routes)
	if err != nil {
		return err
	}

	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if gateway.closed {
		return errors.New("HTTP gateway is shut down")
	}
	if err := gateway.loadConfig(ctx, gatewayConfig(gateway.options, normalizedRoutes, true, requestTrackerID)); err != nil {
		return fmt.Errorf("reconcile embedded Caddy routes: %w", err)
	}
	return nil
}

func (gateway *Gateway) Health(ctx context.Context) error {
	if gateway == nil {
		return errors.New("HTTP gateway is nil")
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if gateway.closed {
		return errors.New("HTTP gateway is shut down")
	}
	request, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodGet, "http://localhost/config/", nil)
	if err != nil {
		return err
	}
	response, err := gateway.client.Do(request)
	if err != nil {
		return fmt.Errorf("probe private Caddy administration: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode >= stdhttp.StatusBadRequest {
		return fmt.Errorf("private Caddy administration returned HTTP %d", response.StatusCode)
	}
	return nil
}

func (gateway *Gateway) Shutdown(ctx context.Context) error {
	if gateway == nil {
		return nil
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if gateway.closed {
		return nil
	}
	gateway.closed = true
	gateway.tracker.stop()

	var shutdownErrors []error
	if err := gateway.loadConfig(ctx, gatewayConfig(gateway.options, nil, false, requestTrackerID)); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("disable Caddy administration: %w", err))
	}
	if err := caddy.Stop(); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("stop embedded Caddy gateway: %w", err))
	}
	transferredListeners.CompareAndDelete(gateway.options.ListenAddress, gateway.listener)
	if err := gateway.listener.close(); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("close HTTP gateway listener: %w", err))
	}
	if err := gateway.tracker.wait(ctx); err != nil {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("wait for active HTTP requests: %w", err))
	}
	requestTrackers.Delete(requestTrackerID)
	gateway.client.CloseIdleConnections()
	if err := os.Remove(gateway.options.AdminSocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		shutdownErrors = append(shutdownErrors, fmt.Errorf("remove Caddy admin socket: %w", err))
	}

	gatewayOwner.Lock()
	if gatewayOwner.active == gateway {
		gatewayOwner.active = nil
	}
	gatewayOwner.Unlock()
	return errors.Join(shutdownErrors...)
}

func (gateway *Gateway) loadConfig(ctx context.Context, config *caddy.Config) error {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("encode Caddy config: %w", err)
	}
	request, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodPost, "http://localhost/load", bytes.NewReader(configJSON))
	if err != nil {
		return fmt.Errorf("create Caddy admin request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := gateway.client.Do(request)
	if err != nil {
		return fmt.Errorf("call private Caddy admin socket: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode >= stdhttp.StatusBadRequest {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 2<<20))
		if readErr != nil {
			return fmt.Errorf("Caddy admin returned HTTP %d and its response could not be read: %w", response.StatusCode, readErr)
		}
		return fmt.Errorf("Caddy admin returned HTTP %d: %s", response.StatusCode, body)
	}
	return nil
}

func normalizeOptions(options Options) (Options, error) {
	if options.ListenAddress == "" {
		options.ListenAddress = "127.0.0.1:80"
	}
	host, port, err := net.SplitHostPort(options.ListenAddress)
	if err != nil {
		return Options{}, fmt.Errorf("HTTP gateway listen address: %w", err)
	}
	address, err := netip.ParseAddr(host)
	if err != nil || address != netip.MustParseAddr("127.0.0.1") {
		return Options{}, errors.New("HTTP gateway must listen on 127.0.0.1")
	}
	parsedPort, err := strconv.Atoi(port)
	if err != nil || parsedPort < 1 || parsedPort > 65535 {
		return Options{}, errors.New("HTTP gateway listen port must be between 1 and 65535")
	}
	if options.AdminSocketPath == "" || !filepath.IsAbs(options.AdminSocketPath) || filepath.Clean(options.AdminSocketPath) != options.AdminSocketPath {
		return Options{}, errors.New("Caddy admin socket path must be a clean absolute path")
	}
	if options.StoragePath == "" {
		options.StoragePath = filepath.Join(filepath.Dir(options.AdminSocketPath), "caddy-storage")
	}
	if !filepath.IsAbs(options.StoragePath) || filepath.Clean(options.StoragePath) != options.StoragePath {
		return Options{}, errors.New("Caddy storage path must be clean and absolute")
	}
	if err := validateGracePeriod(options.GracePeriod); err != nil {
		return Options{}, err
	}
	if options.GracePeriod == 0 {
		options.GracePeriod = defaultGracePeriod
	}
	return options, nil
}

func normalizeListenerOptions(options Options, listener net.Listener) (Options, error) {
	if _, ok := listener.(fileListener); !ok {
		return Options{}, errors.New("HTTP gateway listener must expose its file descriptor")
	}
	if listener.Addr() == nil || (listener.Addr().Network() != "tcp" && listener.Addr().Network() != "tcp4") {
		return Options{}, errors.New("HTTP gateway listener must use TCP")
	}
	address, err := netip.ParseAddrPort(listener.Addr().String())
	if err != nil || address.Addr() != netip.MustParseAddr("127.0.0.1") || address.Port() == 0 {
		return Options{}, errors.New("HTTP gateway listener must be bound to 127.0.0.1")
	}
	if options.ListenAddress == "" {
		options.ListenAddress = address.String()
	}
	normalizedOptions, err := normalizeOptions(options)
	if err != nil {
		return Options{}, err
	}
	if normalizedOptions.ListenAddress != address.String() {
		return Options{}, errors.New("HTTP gateway listen address does not match the provided listener")
	}
	return normalizedOptions, nil
}

func provideTransferredListener(_ context.Context, network, host, portRange string, portOffset uint, _ net.ListenConfig) (any, error) {
	if network != transferredListenerNetwork || portOffset != 0 || strings.Contains(portRange, "-") {
		return nil, errors.New("invalid transferred HTTP gateway listener address")
	}
	address := net.JoinHostPort(host, portRange)
	value, ok := transferredListeners.Load(address)
	if !ok {
		return nil, fmt.Errorf("transferred HTTP gateway listener %s is unavailable", address)
	}
	return value.(*ownedListener).duplicate()
}

func (listener *ownedListener) duplicate() (net.Listener, error) {
	file, err := listener.Listener.(fileListener).File()
	if err != nil {
		return nil, fmt.Errorf("duplicate transferred HTTP gateway listener descriptor: %w", err)
	}
	duplicate, duplicateErr := net.FileListener(file)
	closeErr := file.Close()
	if duplicateErr != nil {
		return nil, fmt.Errorf("create Caddy listener from transferred descriptor: %w", duplicateErr)
	}
	if closeErr != nil {
		_ = duplicate.Close()
		return nil, fmt.Errorf("close intermediate HTTP gateway listener descriptor: %w", closeErr)
	}
	return duplicate, nil
}

func (listener *ownedListener) close() error {
	listener.closeOnce.Do(func() {
		listener.closeErr = listener.Listener.Close()
	})
	return listener.closeErr
}

func newRequestTracker() *requestTracker {
	idle := make(chan struct{})
	close(idle)
	return &requestTracker{idle: idle}
}

func (tracker *requestTracker) begin() bool {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if tracker.stopping {
		return false
	}
	if tracker.active == 0 {
		tracker.idle = make(chan struct{})
	}
	tracker.active++
	return true
}

func (tracker *requestTracker) finish() {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	tracker.active--
	if tracker.active == 0 {
		close(tracker.idle)
	}
}

func (tracker *requestTracker) stop() {
	tracker.mu.Lock()
	tracker.stopping = true
	tracker.mu.Unlock()
}

func (tracker *requestTracker) wait(ctx context.Context) error {
	tracker.mu.Lock()
	idle := tracker.idle
	tracker.mu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func prepareAdminSocket(socketPath string) error {
	parentInfo, err := os.Lstat(filepath.Dir(socketPath))
	if err != nil {
		return fmt.Errorf("inspect Caddy admin directory: %w", err)
	}
	if !parentInfo.IsDir() || parentInfo.Mode().Perm() != 0o700 {
		return errors.New("Caddy admin directory must be a private directory with mode 0700")
	}
	owner, ok := parentInfo.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Getuid() {
		return errors.New("Caddy admin directory must be owned by the current user")
	}

	socketInfo, err := os.Lstat(socketPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect existing Caddy admin socket: %w", err)
	}
	if socketInfo.Mode()&os.ModeSymlink != 0 || socketInfo.Mode()&os.ModeSocket == 0 {
		return errors.New("refuse to replace non-socket Caddy admin path")
	}
	owner, ok = socketInfo.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Getuid() {
		return errors.New("existing Caddy admin socket must be owned by the current user")
	}
	if err := os.Remove(socketPath); err != nil {
		return fmt.Errorf("remove stale Caddy admin socket: %w", err)
	}
	return nil
}

func adminClient(socketPath string) *stdhttp.Client {
	return &stdhttp.Client{
		Transport: &stdhttp.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
			},
		},
	}
}
