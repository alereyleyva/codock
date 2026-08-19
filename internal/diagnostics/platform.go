package diagnostics

import (
	"context"
	"fmt"
	"runtime"
	"sync"
)

type platformObservation struct {
	os   string
	arch string
	err  error
}

func platformChecks(boundary func(context.Context) (string, string, error)) []Check {
	var once sync.Once
	var observed platformObservation
	observe := func(ctx context.Context) platformObservation {
		once.Do(func() { observed.os, observed.arch, observed.err = boundary(ctx) })
		return observed
	}
	return []Check{
		CheckFunc("platform", func(ctx context.Context) Result {
			value := observe(ctx)
			if value.err != nil || (value.os != "darwin" && value.os != "linux") {
				return Failed("platform", value.os, "Codock cannot manage local host networking", "The operating system is not a supported release target", "Use a supported macOS or Linux release")
			}
			return OK("platform", value.os, "Supported release target")
		}),
		CheckFunc("architecture", func(ctx context.Context) Result {
			value := observe(ctx)
			if value.err != nil || (value.arch != "amd64" && value.arch != "arm64") {
				return Failed("architecture", value.arch, "Codock cannot use this release binary", "The architecture is not supported", "Install Codock on amd64 or arm64 hardware")
			}
			return OK("architecture", value.arch, "Supported architecture")
		}),
	}
}

func runtimePlatform(context.Context) (string, string, error) {
	if runtime.GOOS == "" || runtime.GOARCH == "" {
		return "", "", fmt.Errorf("runtime platform is unavailable")
	}
	return runtime.GOOS, runtime.GOARCH, nil
}
