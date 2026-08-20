package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

const serviceFile = "codock.service"

type ServiceMode string

const (
	SystemdUserMode ServiceMode = "systemd-user"
	ForegroundMode  ServiceMode = "foreground"
)

type FileSystem interface {
	MkdirAll(string, os.FileMode) error
	WriteFile(string, []byte, os.FileMode) error
	Remove(string) error
}

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

type ServiceOptions struct {
	HomeDir        string
	ExecutablePath string
	LookupEnv      func(string) (string, bool)
	Files          FileSystem
	Commands       CommandRunner
}

type Service struct {
	executablePath string
	servicePath    string
	files          FileSystem
	commands       CommandRunner
}

func NewService(options ServiceOptions) (*Service, error) {
	if err := validateServicePath("home directory", options.HomeDir); err != nil {
		return nil, err
	}
	if err := validateServicePath("executable path", options.ExecutablePath); err != nil {
		return nil, err
	}
	lookupEnv := options.LookupEnv
	if lookupEnv == nil {
		lookupEnv = func(string) (string, bool) { return "", false }
	}
	configHome := filepath.Join(options.HomeDir, ".config")
	if value, ok := lookupEnv("XDG_CONFIG_HOME"); ok {
		if strings.IndexByte(value, 0) >= 0 {
			return nil, errors.New("XDG_CONFIG_HOME contains a NUL byte")
		}
		if filepath.IsAbs(value) {
			configHome = filepath.Clean(value)
		}
	}
	files := options.Files
	if files == nil {
		files = osFileSystem{}
	}
	commands := options.Commands
	if commands == nil {
		commands = osCommandRunner{}
	}
	return &Service{
		executablePath: options.ExecutablePath,
		servicePath:    filepath.Join(configHome, "systemd", "user", serviceFile),
		files:          files,
		commands:       commands,
	}, nil
}

func (service *Service) Install(ctx context.Context) (ServiceMode, error) {
	if ctx == nil {
		return "", errors.New("service context is required")
	}
	if _, err := service.commands.Run(ctx, "systemctl", "--user", "show-environment"); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return ForegroundMode, nil
	}
	if err := service.files.MkdirAll(filepath.Dir(service.servicePath), 0o700); err != nil {
		return "", fmt.Errorf("create systemd user directory: %w", err)
	}
	if err := service.files.WriteFile(service.servicePath, systemdUserDefinition(service.executablePath), 0o600); err != nil {
		return "", fmt.Errorf("write systemd user service: %w", err)
	}
	if output, err := service.commands.Run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
		return "", serviceCommandError("reload systemd user manager", output, err)
	}
	if output, err := service.commands.Run(ctx, "systemctl", "--user", "enable", serviceFile); err != nil {
		return "", serviceCommandError("enable systemd user service", output, err)
	}
	if output, err := service.commands.Run(ctx, "systemctl", "--user", "restart", serviceFile); err != nil {
		return "", serviceCommandError("restart systemd user service", output, err)
	}
	return SystemdUserMode, nil
}

func (service *Service) Remove(ctx context.Context) error {
	if ctx == nil {
		return errors.New("service context is required")
	}
	if _, err := service.commands.Run(ctx, "systemctl", "--user", "show-environment"); err == nil {
		if _, err := service.commands.Run(ctx, "systemctl", "--user", "cat", serviceFile); err == nil {
			if output, err := service.commands.Run(ctx, "systemctl", "--user", "disable", "--now", serviceFile); err != nil {
				return serviceCommandError("disable systemd user service", output, err)
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := service.files.Remove(service.servicePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove systemd user service: %w", err)
		}
		if output, err := service.commands.Run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return serviceCommandError("reload systemd user manager", output, err)
		}
		return nil
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := service.files.Remove(service.servicePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove systemd user service: %w", err)
	}
	return nil
}

func (service *Service) RunForeground(ctx context.Context) error {
	if ctx == nil {
		return errors.New("service context is required")
	}
	output, err := service.commands.Run(ctx, service.executablePath, "daemon", "run")
	if err != nil {
		return serviceCommandError("run daemon in foreground", output, err)
	}
	return nil
}

func systemdUserDefinition(executablePath string) []byte {
	escapedPath := strings.ReplaceAll(executablePath, "%", "%%")
	return []byte(`[Unit]
Description=Codock per-user daemon

[Service]
Type=simple
ExecStart=` + strconv.Quote(escapedPath) + ` daemon run
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`)
}

func validateServicePath(name, path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s must be a clean absolute path without control characters", name)
	}
	return nil
}

func serviceCommandError(action string, output []byte, err error) error {
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, detail)
}

type osFileSystem struct{}

func (osFileSystem) MkdirAll(path string, mode os.FileMode) error {
	return os.MkdirAll(path, mode)
}

func (osFileSystem) WriteFile(path string, content []byte, mode os.FileMode) error {
	return os.WriteFile(path, content, mode)
}

func (osFileSystem) Remove(path string) error {
	return os.Remove(path)
}

type osCommandRunner struct{}

func (osCommandRunner) Run(ctx context.Context, name string, arguments ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, arguments...).CombinedOutput()
}
