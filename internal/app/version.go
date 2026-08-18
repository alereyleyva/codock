package app

import "github.com/alereyleyva/codock/internal/daemon"

const (
	ProtocolMin = 1
	ProtocolMax = 1
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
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
