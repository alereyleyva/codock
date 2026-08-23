package hosthelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

type ServerOptions struct {
	SocketPath     string
	HostsPath      string
	ReceiptPath    string
	InstallationID string
	AuthorizedUID  int
	LoopbackCIDR   netip.Prefix
	CommandRunner  CommandRunner
	ErrorLog       *log.Logger
	HelperVersion  string
	InstallMode    InstallMode
	FinalCleanup   func() error
}

type Server struct {
	listener      net.Listener
	httpServer    *http.Server
	socketPath    string
	mu            sync.Mutex
	hosts         hostsManager
	loopback      loopbackManager
	listeners     listenerManager
	errorLog      *log.Logger
	uninstall     UninstallOptions
	terminating   bool
	terminated    chan struct{}
	terminateOnce sync.Once
	finalCleanup  func() error
}

type peerIdentity struct {
	uid int
	err error
}

type peerIdentityContextKey struct{}

func NewServer(options ServerOptions) (*Server, error) {
	if err := validateServerOptions(options); err != nil {
		return nil, err
	}
	store, err := openReceiptStore(options.ReceiptPath, options.InstallationID, options.AuthorizedUID, options.LoopbackCIDR)
	if err != nil {
		return nil, err
	}
	runner := options.CommandRunner
	if runner == nil {
		runner = commandRunner{}
	}
	listener, err := net.Listen("unix", options.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("listen on host-helper socket: %w", err)
	}
	if err := os.Chmod(options.SocketPath, 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	server := &Server{listener: listener, socketPath: options.SocketPath, terminated: make(chan struct{}), finalCleanup: options.FinalCleanup}
	server.hosts = hostsManager{path: options.HostsPath, installationID: options.InstallationID, loopbackCIDR: options.LoopbackCIDR, store: store}
	server.loopback = loopbackManager{installationID: options.InstallationID, loopbackCIDR: options.LoopbackCIDR, store: store, adapter: newLoopbackAdapter(runner)}
	server.listeners = listenerManager{installationID: options.InstallationID, loopbackCIDR: options.LoopbackCIDR, store: store}
	server.uninstall = UninstallOptions{
		InstallMode: options.InstallMode,
		ReceiptPath: options.ReceiptPath, EnrollmentReceiptPath: filepath.Join(filepath.Dir(options.ReceiptPath), EnrollmentReceiptFilename), HostsPath: options.HostsPath,
		InstallationID: options.InstallationID, AuthorizedUID: options.AuthorizedUID, LoopbackCIDR: options.LoopbackCIDR,
		CloseListener: func(context.Context, string) error { return nil },
		RemoveAliases: func(ctx context.Context, aliases []string) error {
			_, err := server.loopback.adapter.Reconcile(ctx, aliases, nil)
			return err
		},
	}
	inspection := InstallationInspection{
		HelperVersion: options.HelperVersion, ProtocolVersion: ProtocolVersion, InstallMode: options.InstallMode,
		AuthorizedUID: options.AuthorizedUID, LoopbackCIDR: options.LoopbackCIDR.String(),
	}
	if inspection.HelperVersion == "" {
		inspection.HelperVersion = "dev"
	}
	if inspection.InstallMode == "" {
		inspection.InstallMode = InstallModeSourceDevelopment
	}
	router := http.NewServeMux()
	router.HandleFunc("POST /v1/hosts/reconcile", server.reconcileHosts)
	router.HandleFunc("POST /v1/loopback/reconcile", server.reconcileLoopback)
	router.HandleFunc("POST /v1/listeners/acquire", server.acquireListener)
	router.HandleFunc("POST /v1/installations/{installation_id}/uninstall", server.uninstallInstallation)
	router.HandleFunc("GET /v1/installations/{installation_id}", server.inspectInstallation(inspection))
	router.HandleFunc("/", func(response http.ResponseWriter, _ *http.Request) {
		writeProblem(response, http.StatusNotFound, domain.NewProblem(domain.ErrorCodeNotFound, "The requested host-helper resource is unavailable.", "request_path", "Use a supported host-helper API path.", nil))
	})
	errorLog := options.ErrorLog
	if errorLog == nil {
		errorLog = log.New(os.Stderr, "", 0)
	}
	server.errorLog = errorLog
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	server.httpServer = &http.Server{
		Handler:           server.middleware(router, options.AuthorizedUID),
		ReadTimeout:       10 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		Protocols:         protocols,
		ErrorLog:          errorLog,
		ConnContext: func(ctx context.Context, connection net.Conn) context.Context {
			uid, peerErr := peerUID(connection)
			return context.WithValue(ctx, peerIdentityContextKey{}, peerIdentity{uid: uid, err: peerErr})
		},
	}
	return server, nil
}

func (server *Server) inspectInstallation(base InstallationInspection) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		if request.PathValue("installation_id") != server.uninstall.InstallationID {
			writeProblem(response, http.StatusNotFound, domain.NewProblem(domain.ErrorCodeNotFound, "The host-helper installation is unavailable.", request.PathValue("installation_id"), "Use the enrolled installation ID.", nil))
			return
		}
		server.mu.Lock()
		if server.terminating {
			server.mu.Unlock()
			writeProblem(response, http.StatusUnauthorized, uninstalledProblem())
			return
		}
		inspection := base
		if server.hosts.store.state.Hosts != nil {
			inspection.CurrentGenerations.Hosts = server.hosts.store.state.Hosts.Generation
		}
		if server.hosts.store.state.Loopback != nil {
			inspection.CurrentGenerations.Loopback = server.hosts.store.state.Loopback.Generation
		}
		server.mu.Unlock()
		writeJSON(response, http.StatusOK, inspection)
	}
}

func (server *Server) uninstallInstallation(response http.ResponseWriter, request *http.Request) {
	if request.PathValue("installation_id") != server.uninstall.InstallationID {
		writeProblem(response, http.StatusNotFound, domain.NewProblem(domain.ErrorCodeNotFound, "The host-helper installation is unavailable.", request.PathValue("installation_id"), "Use the enrolled installation ID.", nil))
		return
	}
	var typedRequest UninstallRequest
	if err := decodeStrict(request.Body, &typedRequest); err != nil {
		writeProblem(response, http.StatusBadRequest, invalidArgumentProblem(err))
		return
	}
	server.mu.Lock()
	if server.terminating {
		server.mu.Unlock()
		writeProblem(response, http.StatusUnauthorized, uninstalledProblem())
		return
	}
	options := server.uninstall
	options.Generation = typedRequest.Generation
	options.BeforeReceiptRemoval = func() {
		server.terminating = true
		_ = server.listener.Close()
	}
	result, err := Uninstall(request.Context(), options)
	if err == nil && result.ReceiptRemoved {
		if !server.terminating {
			server.terminating = true
			_ = server.listener.Close()
		}
	}
	server.mu.Unlock()
	if err != nil {
		writeServerError(response, err)
		if serverIsTerminating(server) {
			_ = http.NewResponseController(response).Flush()
			go server.finishTermination(false)
		}
		return
	}
	writeJSON(response, http.StatusOK, result)
	if result.ReceiptRemoved {
		flushErr := http.NewResponseController(response).Flush()
		go server.finishTermination(flushErr == nil)
	}
}

func serverIsTerminating(server *Server) bool {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.terminating
}

func (server *Server) Serve() error {
	err := server.httpServer.Serve(server.listener)
	server.mu.Lock()
	terminating := server.terminating
	server.mu.Unlock()
	if terminating {
		<-server.terminated
		return http.ErrServerClosed
	}
	return err
}

func (server *Server) finishTermination(runFinalCleanup bool) {
	server.terminateOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = server.httpServer.Shutdown(ctx)
		cancel()
		_ = os.Remove(server.socketPath)
		if runFinalCleanup && server.finalCleanup != nil {
			if err := server.finalCleanup(); err != nil {
				server.errorLog.Printf("host-helper final cleanup failed: %v", err)
			}
		}
		close(server.terminated)
	})
}

func (server *Server) Close() error {
	if server == nil || server.httpServer == nil {
		return nil
	}
	err := server.httpServer.Close()
	if removeErr := os.Remove(server.socketPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) && err == nil {
		err = removeErr
	}
	return err
}

func (server *Server) Shutdown(ctx context.Context) error {
	if server == nil || server.httpServer == nil {
		return nil
	}
	err := server.httpServer.Shutdown(ctx)
	if removeErr := os.Remove(server.socketPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) && err == nil {
		err = removeErr
	}
	return err
}

func (server *Server) middleware(next http.Handler, authorizedUID int) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		server.mu.Lock()
		terminating := server.terminating
		server.mu.Unlock()
		if terminating {
			writeProblem(response, http.StatusUnauthorized, uninstalledProblem())
			return
		}
		identity, ok := request.Context().Value(peerIdentityContextKey{}).(peerIdentity)
		if !ok || identity.err != nil || identity.uid != authorizedUID {
			writeProblem(response, http.StatusUnauthorized, domain.NewProblem(domain.ErrorCodeUnauthorized, "The local host-helper peer is not authorized.", "host_helper_socket", "Run Codock as the user enrolled with the host helper.", nil))
			return
		}
		if request.ContentLength > MaxRequestBodyBytes {
			writeProblem(response, http.StatusBadRequest, invalidArgumentProblem(errors.New("request body is too large")))
			return
		}
		request.Body = http.MaxBytesReader(response, request.Body, MaxRequestBodyBytes)
		defer func() {
			if recovered := recover(); recovered != nil {
				server.errorLog.Printf("host-helper request panicked: %v", recovered)
				writeProblem(response, http.StatusInternalServerError, domain.NewProblem(domain.ErrorCodeInternal, "The host helper could not complete the request.", "host_helper", "Retry the operation, then run repair if it continues to fail.", nil))
			}
		}()
		next.ServeHTTP(response, request)
	})
}

func (server *Server) reconcileHosts(response http.ResponseWriter, request *http.Request) {
	var typedRequest HostsRequest
	if err := decodeStrict(request.Body, &typedRequest); err != nil {
		writeProblem(response, http.StatusBadRequest, invalidArgumentProblem(err))
		return
	}
	server.mu.Lock()
	if server.terminating {
		server.mu.Unlock()
		writeProblem(response, http.StatusUnauthorized, uninstalledProblem())
		return
	}
	result, err := func() (ReconcileResponse, error) {
		defer server.mu.Unlock()
		return server.hosts.reconcile(typedRequest)
	}()
	if err != nil {
		server.logInternalError(err)
		writeServerError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (server *Server) reconcileLoopback(response http.ResponseWriter, request *http.Request) {
	var typedRequest LoopbackRequest
	if err := decodeStrict(request.Body, &typedRequest); err != nil {
		writeProblem(response, http.StatusBadRequest, invalidArgumentProblem(err))
		return
	}
	server.mu.Lock()
	if server.terminating {
		server.mu.Unlock()
		writeProblem(response, http.StatusUnauthorized, uninstalledProblem())
		return
	}
	result, err := func() (ReconcileResponse, error) {
		defer server.mu.Unlock()
		return server.loopback.reconcile(request.Context(), typedRequest)
	}()
	if err != nil {
		server.logInternalError(err)
		writeServerError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (server *Server) acquireListener(response http.ResponseWriter, request *http.Request) {
	var typedRequest ListenerRequest
	if err := decodeStrict(request.Body, &typedRequest); err != nil {
		writeProblem(response, http.StatusBadRequest, invalidArgumentProblem(err))
		return
	}
	server.mu.Lock()
	if server.terminating {
		server.mu.Unlock()
		writeProblem(response, http.StatusUnauthorized, uninstalledProblem())
		return
	}
	listener, metadata, err := func() (net.Listener, ListenerResponse, error) {
		defer server.mu.Unlock()
		return server.listeners.acquire(request.Context(), typedRequest)
	}()
	if err != nil {
		server.logInternalError(err)
		writeServerError(response, err)
		return
	}
	if err := transferListener(response, listener, metadata); err != nil {
		_ = listener.Close()
		server.errorLog.Printf("host-helper listener transfer failed: %v", err)
	}
}

func (server *Server) logInternalError(err error) {
	var problem *domain.Problem
	if !errors.As(err, &problem) {
		server.errorLog.Printf("host-helper request failed: %v", err)
	}
}

func uninstalledProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeUnauthorized, "The host-helper enrollment was removed.", "host_helper_socket", "Complete Codock user-runtime cleanup before enrolling again.", nil)
}

func transferListener(response http.ResponseWriter, listener net.Listener, metadata ListenerResponse) error {
	hijacker, ok := response.(http.Hijacker)
	if !ok {
		return errors.New("host-helper response does not support connection handoff")
	}
	connection, buffered, err := hijacker.Hijack()
	if err != nil {
		return err
	}
	defer connection.Close()
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		return errors.New("host-helper descriptor transfer requires a Unix connection")
	}
	tcpListener, ok := listener.(*net.TCPListener)
	if !ok {
		return errors.New("host-helper acquired a non-TCP listener")
	}
	file, err := tcpListener.File()
	if err != nil {
		return err
	}
	defer file.Close()
	body, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if _, err := fmt.Fprintf(buffered, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(body)); err != nil {
		return err
	}
	if _, err := buffered.Write(body); err != nil {
		return err
	}
	if err := buffered.Flush(); err != nil {
		return err
	}
	if err := sendFileDescriptor(unixConnection, int(file.Fd())); err != nil {
		return err
	}
	return listener.Close()
}

func writeServerError(response http.ResponseWriter, err error) {
	var problem *domain.Problem
	if errors.As(err, &problem) {
		status := http.StatusConflict
		if problem.Code == domain.ErrorCodeInvalidArgument {
			status = http.StatusBadRequest
		}
		if problem.Code == domain.ErrorCodeUnauthorized {
			status = http.StatusUnauthorized
		}
		writeProblem(response, status, problem)
		return
	}
	writeProblem(response, http.StatusInternalServerError, domain.NewProblem(domain.ErrorCodeInternal, "The host helper could not complete the request.", "host_helper", "Retry the operation, then run repair if it continues to fail.", nil))
}

func writeProblem(response http.ResponseWriter, status int, problem *domain.Problem) {
	writeJSON(response, status, ErrorEnvelope{Error: *problem})
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func validateServerOptions(options ServerOptions) error {
	for name, path := range map[string]string{"socket": options.SocketPath, "hosts": options.HostsPath, "receipt": options.ReceiptPath} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("host-helper %s path must be clean and absolute", name)
		}
	}
	if !installationIDPattern.MatchString(options.InstallationID) || strings.TrimSpace(options.InstallationID) != options.InstallationID || options.AuthorizedUID < 0 {
		return errors.New("host-helper installation ID or authorized UID is invalid")
	}
	if options.HelperVersion != "" && strings.TrimSpace(options.HelperVersion) != options.HelperVersion {
		return errors.New("host-helper version is invalid")
	}
	if options.InstallMode != "" && options.InstallMode != InstallModeRelease && options.InstallMode != InstallModeSourceDevelopment {
		return errors.New("host-helper install mode is invalid")
	}
	if !options.LoopbackCIDR.IsValid() || !options.LoopbackCIDR.Addr().Is4() || !netip.MustParsePrefix("127.0.0.0/8").Contains(options.LoopbackCIDR.Addr()) || options.LoopbackCIDR.Bits() < 8 {
		return errors.New("host-helper loopback CIDR must be an IPv4 prefix inside 127.0.0.0/8")
	}
	if _, err := os.Stat(filepath.Dir(options.SocketPath)); err != nil {
		return fmt.Errorf("inspect host-helper socket directory: %w", err)
	}
	if _, err := os.Stat(options.HostsPath); err != nil {
		return fmt.Errorf("inspect hosts path: %w", err)
	}
	return nil
}
