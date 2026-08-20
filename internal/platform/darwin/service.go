package darwin

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	serviceLabel = "com.codock.daemon"
	serviceFile  = serviceLabel + ".plist"
	launchctl    = "/bin/launchctl"
)

type ServiceMode string

const (
	LaunchAgentMode ServiceMode = "launchagent"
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
	UID            int
	ExecutablePath string
	Files          FileSystem
	Commands       CommandRunner
}

type Service struct {
	uid            int
	homeDir        string
	executablePath string
	servicePath    string
	files          FileSystem
	commands       CommandRunner
}

func NewService(options ServiceOptions) (*Service, error) {
	if err := validateAbsolutePath("home directory", options.HomeDir); err != nil {
		return nil, err
	}
	if options.UID < 0 {
		return nil, errors.New("UID must not be negative")
	}
	if err := validateAbsolutePath("executable path", options.ExecutablePath); err != nil {
		return nil, err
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
		uid:            options.UID,
		homeDir:        options.HomeDir,
		executablePath: options.ExecutablePath,
		servicePath:    filepath.Join(options.HomeDir, "Library", "LaunchAgents", serviceFile),
		files:          files,
		commands:       commands,
	}, nil
}

func (service *Service) Install(ctx context.Context) (ServiceMode, error) {
	if ctx == nil {
		return "", errors.New("service context is required")
	}
	domain := fmt.Sprintf("gui/%d", service.uid)
	if _, err := service.commands.Run(ctx, launchctl, "print", domain); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return ForegroundMode, nil
	}
	if err := service.files.MkdirAll(filepath.Dir(service.servicePath), 0o700); err != nil {
		return "", fmt.Errorf("create LaunchAgents directory: %w", err)
	}
	if err := service.files.WriteFile(service.servicePath, launchAgentDefinition(service.executablePath, service.homeDir), 0o600); err != nil {
		return "", fmt.Errorf("write LaunchAgent: %w", err)
	}
	target := domain + "/" + serviceLabel
	if _, err := service.commands.Run(ctx, launchctl, "print", target); err == nil {
		if output, err := service.commands.Run(ctx, launchctl, "bootout", domain, service.servicePath); err != nil {
			return "", commandError("stop existing LaunchAgent", output, err)
		}
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if output, err := service.commands.Run(ctx, launchctl, "bootstrap", domain, service.servicePath); err != nil {
		return "", commandError("bootstrap LaunchAgent", output, err)
	}
	if output, err := service.commands.Run(ctx, launchctl, "kickstart", "-k", target); err != nil {
		return "", commandError("start LaunchAgent", output, err)
	}
	return LaunchAgentMode, nil
}

func (service *Service) Remove(ctx context.Context) error {
	if ctx == nil {
		return errors.New("service context is required")
	}
	domain := fmt.Sprintf("gui/%d", service.uid)
	if _, err := service.commands.Run(ctx, launchctl, "print", domain); err == nil {
		target := domain + "/" + serviceLabel
		if _, err := service.commands.Run(ctx, launchctl, "print", target); err == nil {
			if output, err := service.commands.Run(ctx, launchctl, "bootout", domain, service.servicePath); err != nil {
				return commandError("stop LaunchAgent", output, err)
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := service.files.Remove(service.servicePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove LaunchAgent: %w", err)
	}
	return nil
}

func (service *Service) RunForeground(ctx context.Context) error {
	if ctx == nil {
		return errors.New("service context is required")
	}
	output, err := service.commands.Run(ctx, service.executablePath, "daemon", "run")
	if err != nil {
		return commandError("run daemon in foreground", output, err)
	}
	return nil
}

func launchAgentDefinition(executablePath, homeDir string) []byte {
	var escapedExecutable, escapedHome bytes.Buffer
	_ = xml.EscapeText(&escapedExecutable, []byte(executablePath))
	_ = xml.EscapeText(&escapedHome, []byte(homeDir))
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.codock.daemon</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + escapedExecutable.String() + `</string>
    <string>daemon</string>
    <string>run</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>` + escapedHome.String() + `</string>
    <key>PATH</key>
    <string>/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
`)
}

func validateAbsolutePath(name, path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s must be a clean absolute path without control characters", name)
	}
	return nil
}

func commandError(action string, output []byte, err error) error {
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
