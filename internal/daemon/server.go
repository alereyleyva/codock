package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/platform"
)

const (
	DefaultReadTimeout       = 10 * time.Second
	DefaultReadHeaderTimeout = 5 * time.Second
	DefaultWriteTimeout      = 30 * time.Second
	DefaultIdleTimeout       = 30 * time.Second
)

type ServerOptions struct {
	SocketPath        string
	AuthorizedUID     int
	BuildInfo         BuildInfo
	InstallationID    string
	Handler           http.Handler
	ErrorLog          *log.Logger
	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

type Server struct {
	listener   net.Listener
	httpServer *http.Server
	socketPath string
}

type peerIdentity struct {
	uid int
	err error
}

type peerIdentityContextKey struct{}

type responseCallbacksContextKey struct{}

type responseCallbacks struct {
	callbacks []func()
}

func NewServer(options ServerOptions) (*Server, error) {
	if err := validateServerOptions(options); err != nil {
		return nil, err
	}
	if err := validateRuntimeDirectory(filepath.Dir(options.SocketPath), os.Getuid()); err != nil {
		return nil, err
	}
	listener, err := net.Listen("unix", options.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("listen on daemon socket: %w", err)
	}
	if err := os.Chmod(options.SocketPath, platform.PrivateFileMode); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("set daemon socket mode: %w", err)
	}

	readTimeout := durationOrDefault(options.ReadTimeout, DefaultReadTimeout)
	readHeaderTimeout := durationOrDefault(options.ReadHeaderTimeout, DefaultReadHeaderTimeout)
	writeTimeout := durationOrDefault(options.WriteTimeout, DefaultWriteTimeout)
	idleTimeout := durationOrDefault(options.IdleTimeout, DefaultIdleTimeout)
	router := http.NewServeMux()
	server := &Server{listener: listener, socketPath: options.SocketPath}
	router.HandleFunc("POST /daemon/info", server.handshakeHandler(options))
	router.HandleFunc("/daemon/info", wrongMethodHandler)
	if options.Handler != nil {
		router.Handle("/", options.Handler)
	} else {
		router.HandleFunc("/", notFoundHandler)
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	errorLog := options.ErrorLog
	if errorLog == nil {
		errorLog = log.New(os.Stderr, "", 0)
	}
	server.httpServer = &http.Server{
		Handler:           serverMiddleware(router, options.AuthorizedUID),
		ReadTimeout:       readTimeout,
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    16 * 1024,
		Protocols:         protocols,
		ErrorLog:          errorLog,
		ConnContext: func(ctx context.Context, connection net.Conn) context.Context {
			uid, err := peerUID(connection)
			return context.WithValue(ctx, peerIdentityContextKey{}, peerIdentity{uid: uid, err: err})
		},
	}
	return server, nil
}

func (server *Server) Serve() error {
	return server.httpServer.Serve(server.listener)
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

func (server *Server) handshakeHandler(options ServerOptions) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		var handshake HandshakeRequest
		if err := DecodeStrict(request.Body, &handshake); err != nil {
			writeProblem(response, http.StatusBadRequest, domain.NewProblem(
				domain.ErrorCodeInvalidArgument,
				"The daemon handshake request is not valid JSON.",
				"request_body",
				"Upgrade the CLI if needed, then retry the command.",
				nil,
			))
			return
		}
		if strings.TrimSpace(handshake.CLIVersion) == "" || handshake.ProtocolMin <= 0 || handshake.ProtocolMax < handshake.ProtocolMin {
			writeProblem(response, http.StatusBadRequest, domain.NewProblem(
				domain.ErrorCodeInvalidArgument,
				"The daemon handshake fields are invalid.",
				"request_body",
				"Upgrade the CLI if needed, then retry the command.",
				nil,
			))
			return
		}
		selectedProtocol := min(handshake.ProtocolMax, options.BuildInfo.ProtocolMax)
		if selectedProtocol < max(handshake.ProtocolMin, options.BuildInfo.ProtocolMin) {
			writeProblem(response, http.StatusConflict, domain.NewProblem(
				domain.ErrorCode("incompatible_protocol"),
				"The CLI and daemon do not support a common protocol version.",
				"daemon_protocol",
				"Restart the daemon after upgrading Codock so the CLI and daemon versions match.",
				map[string]any{
					"cli_protocol_min":    handshake.ProtocolMin,
					"cli_protocol_max":    handshake.ProtocolMax,
					"daemon_protocol_min": options.BuildInfo.ProtocolMin,
					"daemon_protocol_max": options.BuildInfo.ProtocolMax,
				},
			))
			return
		}
		writeJSON(response, http.StatusOK, HandshakeResponse{
			DaemonVersion:    options.BuildInfo.Version,
			ProtocolMin:      options.BuildInfo.ProtocolMin,
			ProtocolMax:      options.BuildInfo.ProtocolMax,
			SelectedProtocol: selectedProtocol,
			InstallationID:   options.InstallationID,
		})
	}
}

func serverMiddleware(next http.Handler, authorizedUID int) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		buffered := &bufferedResponse{header: make(http.Header), status: http.StatusOK}
		callbacks := &responseCallbacks{}
		request = request.WithContext(context.WithValue(request.Context(), responseCallbacksContextKey{}, callbacks))
		defer func() {
			if recover() != nil {
				writeProblem(response, http.StatusInternalServerError, domain.NewProblem(
					domain.ErrorCodeInternal,
					"Codock could not complete the request.",
					"daemon",
					"Retry the command. If it fails again, run codock doctor.",
					nil,
				))
				return
			}
			buffered.flush(response)
			for _, callback := range callbacks.callbacks {
				callback()
			}
		}()

		identity, ok := request.Context().Value(peerIdentityContextKey{}).(peerIdentity)
		if !ok || identity.err != nil || identity.uid != authorizedUID {
			writeProblem(buffered, http.StatusUnauthorized, domain.NewProblem(
				domain.ErrorCodeUnauthorized,
				"The local daemon peer is not authorized.",
				"daemon_socket",
				"Run the command as the user who owns the Codock daemon.",
				nil,
			))
			return
		}
		if request.ContentLength > MaxRequestBodyBytes {
			writeProblem(buffered, http.StatusBadRequest, requestBodyProblem())
			return
		}
		request.Body = http.MaxBytesReader(buffered, request.Body, MaxRequestBodyBytes)
		next.ServeHTTP(buffered, request)
	})
}

func runAfterResponse(ctx context.Context, callback func()) {
	if callback == nil {
		return
	}
	if callbacks, ok := ctx.Value(responseCallbacksContextKey{}).(*responseCallbacks); ok {
		callbacks.callbacks = append(callbacks.callbacks, callback)
		return
	}
	go callback()
}

type bufferedResponse struct {
	header http.Header
	body   strings.Builder
	status int
}

func (response *bufferedResponse) Header() http.Header {
	return response.header
}

func (response *bufferedResponse) WriteHeader(status int) {
	response.status = status
}

func (response *bufferedResponse) Write(data []byte) (int, error) {
	return response.body.Write(data)
}

func (response *bufferedResponse) flush(target http.ResponseWriter) {
	for name, values := range response.header {
		target.Header()[name] = values
	}
	target.WriteHeader(response.status)
	_, _ = target.Write([]byte(response.body.String()))
}

func writeProblem(response http.ResponseWriter, status int, problem *domain.Problem) {
	writeJSON(response, status, ErrorEnvelope{Error: *problem})
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func notFoundHandler(response http.ResponseWriter, _ *http.Request) {
	writeProblem(response, http.StatusNotFound, domain.NewProblem(
		domain.ErrorCodeNotFound,
		"The requested daemon resource is not available.",
		"request_path",
		"Check the command and retry the request.",
		nil,
	))
}

func wrongMethodHandler(response http.ResponseWriter, _ *http.Request) {
	writeProblem(response, http.StatusBadRequest, domain.NewProblem(
		domain.ErrorCodeInvalidArgument,
		"The daemon request method is not valid for this resource.",
		"request_method",
		"Retry the command with a supported Codock CLI.",
		nil,
	))
}

func requestBodyProblem() *domain.Problem {
	return domain.NewProblem(
		domain.ErrorCodeInvalidArgument,
		"The daemon request body exceeds the fixed size limit.",
		"request_body",
		"Reduce the request size and retry the command.",
		nil,
	)
}

func validateServerOptions(options ServerOptions) error {
	if options.AuthorizedUID < 0 {
		return errors.New("authorized UID must not be negative")
	}
	if !filepath.IsAbs(options.SocketPath) || filepath.Clean(options.SocketPath) != options.SocketPath {
		return errors.New("daemon socket path must be clean and absolute")
	}
	if options.BuildInfo.ProtocolMin <= 0 || options.BuildInfo.ProtocolMax < options.BuildInfo.ProtocolMin {
		return errors.New("daemon protocol range is invalid")
	}
	if strings.TrimSpace(options.BuildInfo.Version) == "" || strings.TrimSpace(options.InstallationID) == "" {
		return errors.New("daemon version and installation ID are required")
	}
	return nil
}

func validateRuntimeDirectory(path string, uid int) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect daemon runtime directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("daemon runtime path must be a directory, not a symlink")
	}
	if info.Mode().Perm() != platform.PrivateDirMode {
		return fmt.Errorf("daemon runtime directory mode is %#o, want %#o", info.Mode().Perm(), platform.PrivateDirMode)
	}
	return validateFileOwner("daemon runtime directory", info, uid)
}

func validateFileOwner(name string, info os.FileInfo, uid int) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("inspect %s owner", name)
	}
	if int(stat.Uid) != uid {
		return fmt.Errorf("%s owner is %d, want %d", name, stat.Uid, uid)
	}
	return nil
}

func durationOrDefault(value, fallback time.Duration) time.Duration {
	if value == 0 {
		return fallback
	}
	return value
}
