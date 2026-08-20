package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

var (
	installMode = string(hosthelper.InstallModeSourceDevelopment)
	version     = "dev"
	commit      = "unknown"
	buildDate   = "unknown"
)

type commandOptions struct {
	enroll func([]string) error
	serve  func(context.Context) error
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mode := hosthelper.InstallMode(installMode)
	profile, paths, err := hosthelper.DefaultRuntimeProfile(mode)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	options := commandOptions{
		enroll: func(arguments []string) error { return hosthelper.RunEnrollment(arguments, mode, os.Stdout) },
		serve: func(ctx context.Context) error {
			return hosthelper.ServeRuntime(ctx, hosthelper.ServeRuntimeOptions{Profile: profile, Paths: paths, HelperVersion: version})
		},
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, options))
}

func run(ctx context.Context, arguments []string, _, stderr io.Writer, options commandOptions) int {
	if len(arguments) == 0 {
		writeUsage(stderr)
		return 2
	}
	var err error
	switch arguments[0] {
	case "enroll":
		if options.enroll == nil {
			err = fmt.Errorf("host-helper enrollment is unavailable")
		} else {
			err = options.enroll(arguments[1:])
		}
	case "serve":
		if len(arguments) != 1 {
			writeUsage(stderr)
			return 2
		}
		if options.serve == nil {
			err = fmt.Errorf("host-helper serve is unavailable")
		} else {
			err = options.serve(ctx)
		}
	default:
		writeUsage(stderr)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func writeUsage(output io.Writer) {
	_, _ = io.WriteString(output, "Usage: codock-host-helper enroll --installation <opaque-id> --uid <local-uid> --loopback-cidr <127/8-cidr>\n       codock-host-helper serve\n")
}
