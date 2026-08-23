package app

import (
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/hosthelper"
)

const (
	ProtocolMin = 1
	ProtocolMax = 1
)

var (
	version          = "dev"
	commit           = "unknown"
	buildDate        = "unknown"
	installMode      = string(hosthelper.InstallModeSourceDevelopment)
	releaseAuthority = "unconfigured"
)

type BuildInfo = daemon.BuildInfo

func CurrentBuildInfo() BuildInfo {
	return BuildInfo{
		Version:     version,
		Commit:      commit,
		BuildDate:   buildDate,
		ProtocolMin: ProtocolMin,
		ProtocolMax: ProtocolMax,
	}
}

func CurrentInstallMode() hosthelper.InstallMode {
	return hosthelper.InstallMode(installMode)
}

func CurrentReleaseAuthority() string {
	return releaseAuthority
}
