package app

import (
	"context"
	"os"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

type HostHelperOptions struct {
	Profile      hosthelper.RuntimeProfile
	Paths        hosthelper.RuntimePaths
	EffectiveUID func() int
	OwnerUID     func(string, os.FileInfo) (int, error)
	Chown        func(string, int, int) error
}

func ServeHostHelper(ctx context.Context, options HostHelperOptions) error {
	return hosthelper.ServeRuntime(ctx, hosthelper.ServeRuntimeOptions{
		Profile:       options.Profile,
		Paths:         options.Paths,
		HelperVersion: CurrentBuildInfo().Version,
		EffectiveUID:  options.EffectiveUID,
		OwnerUID:      options.OwnerUID,
		Chown:         options.Chown,
	})
}
