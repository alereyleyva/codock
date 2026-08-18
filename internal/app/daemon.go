package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/logging"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/state"
)

const (
	StateDatabaseFile  = "codock.db"
	DaemonLockFile     = "codock.lock"
	DaemonLogFile      = "codock.log"
	InstallationIDFile = "installation-id"
)

type DaemonOptions struct {
	Paths           platform.Paths
	BuildInfo       BuildInfo
	InstallationID  string
	AuthorizedUID   int
	LogWriter       io.Writer
	ShutdownTimeout time.Duration
}

func RunDaemon(ctx context.Context, options DaemonOptions) (result error) {
	if ctx == nil {
		return errors.New("daemon context is required")
	}
	paths, err := resolveDaemonPaths(options.Paths)
	if err != nil {
		return err
	}
	if err := daemon.PrepareRuntime(paths); err != nil {
		return fmt.Errorf("prepare daemon runtime: %w", err)
	}

	logWriter, closeLog, err := daemonLogWriter(paths.StateDir, options.LogWriter)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, closeLog()) }()
	logger := logging.New(logWriter, nil)

	processLock, err := daemon.AcquireProcessLock(filepath.Join(paths.RuntimeDir, DaemonLockFile))
	if err != nil {
		return fmt.Errorf("acquire daemon singleton: %w", err)
	}
	defer func() { result = errors.Join(result, processLock.Release()) }()

	if err := daemon.CleanupSocket(paths.DaemonSocket); err != nil {
		return fmt.Errorf("prepare daemon socket: %w", err)
	}
	store, err := state.Open(ctx, filepath.Join(paths.StateDir, StateDatabaseFile))
	if err != nil {
		if contextEnded(ctx, err) {
			return nil
		}
		return fmt.Errorf("open daemon state: %w", err)
	}
	defer func() { result = errors.Join(result, store.Close()) }()

	installationID, err := resolveInstallationID(paths.StateDir, options.InstallationID)
	if err != nil {
		return err
	}
	buildInfo := options.BuildInfo
	if buildInfo.ProtocolMin == 0 {
		buildInfo = CurrentBuildInfo()
	}
	authorizedUID := options.AuthorizedUID
	if authorizedUID == 0 && os.Getuid() != 0 {
		authorizedUID = os.Getuid()
	}
	server, err := daemon.NewServer(daemon.ServerOptions{
		SocketPath:     paths.DaemonSocket,
		AuthorizedUID:  authorizedUID,
		BuildInfo:      buildInfo,
		InstallationID: installationID,
		ErrorLog:       slog.NewLogLogger(logger.Handler(), slog.LevelError),
	})
	if err != nil {
		return fmt.Errorf("start daemon protocol server: %w", err)
	}
	defer func() {
		if err := server.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			result = errors.Join(result, fmt.Errorf("close daemon server: %w", err))
		}
	}()

	logger.InfoContext(ctx, "daemon started", "version", buildInfo.Version)
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve() }()

	select {
	case err := <-serveResult:
		if err == nil || errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve daemon protocol: %w", err)
	case <-ctx.Done():
		shutdownTimeout := options.ShutdownTimeout
		if shutdownTimeout <= 0 {
			shutdownTimeout = 5 * time.Second
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		serveErr := <-serveResult
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		logger.Info("daemon stopped")
		return errors.Join(shutdownErr, serveErr)
	}
}

func resolveDaemonPaths(paths platform.Paths) (platform.Paths, error) {
	if paths != (platform.Paths{}) {
		return paths, nil
	}
	resolved, err := platform.Current()
	if err != nil {
		return platform.Paths{}, fmt.Errorf("resolve daemon paths: %w", err)
	}
	return resolved, nil
}

func daemonLogWriter(stateDir string, writer io.Writer) (io.Writer, func() error, error) {
	if writer != nil {
		return writer, func() error { return nil }, nil
	}
	path := filepath.Join(stateDir, DaemonLogFile)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, platform.PrivateFileMode)
	if err != nil {
		return nil, nil, fmt.Errorf("open daemon log: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("inspect daemon log: %w", err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, errors.New("daemon log is not a regular file")
	}
	if err := file.Chmod(platform.PrivateFileMode); err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("secure daemon log: %w", err)
	}
	return file, file.Close, nil
}

func resolveInstallationID(stateDir, configured string) (string, error) {
	if strings.TrimSpace(configured) != "" {
		return configured, nil
	}
	path := filepath.Join(stateDir, InstallationIDFile)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		defer file.Close()
		info, statErr := file.Stat()
		if statErr != nil {
			return "", fmt.Errorf("inspect installation ID: %w", statErr)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != platform.PrivateFileMode {
			return "", errors.New("installation ID file must be a private regular file")
		}
		value, readErr := io.ReadAll(io.LimitReader(file, 256))
		if readErr != nil {
			return "", fmt.Errorf("read installation ID: %w", readErr)
		}
		installationID := strings.TrimSpace(string(value))
		if installationID == "" {
			return "", errors.New("installation ID file is empty")
		}
		return installationID, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("open installation ID: %w", err)
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate installation ID: %w", err)
	}
	installationID := "codock-" + hex.EncodeToString(random)
	file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, platform.PrivateFileMode)
	if err != nil {
		return "", fmt.Errorf("create installation ID: %w", err)
	}
	if _, err := io.WriteString(file, installationID+"\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write installation ID: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("sync installation ID: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close installation ID: %w", err)
	}
	return installationID, nil
}

func contextEnded(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, ctx.Err())
}
