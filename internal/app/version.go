package app

const (
	ProtocolMin = 1
	ProtocolMax = 1
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

type BuildInfo struct {
	Version     string
	Commit      string
	BuildDate   string
	ProtocolMin int
	ProtocolMax int
}

func CurrentBuildInfo() BuildInfo {
	return BuildInfo{
		Version:     version,
		Commit:      commit,
		BuildDate:   buildDate,
		ProtocolMin: ProtocolMin,
		ProtocolMax: ProtocolMax,
	}
}
