package darwin

import (
	"path/filepath"
	"strconv"
)

type Paths struct {
	ConfigDir    string
	StateDir     string
	RuntimeDir   string
	GeneratedDir string
	DaemonSocket string
}

func Resolve(homeDir string, uid int) Paths {
	applicationSupport := filepath.Join(homeDir, "Library", "Application Support", "Codock")
	runtimeDir := filepath.Join("/tmp", "codock-"+strconv.Itoa(uid))
	return Paths{
		ConfigDir:    applicationSupport,
		StateDir:     applicationSupport,
		RuntimeDir:   runtimeDir,
		GeneratedDir: filepath.Join(applicationSupport, "generated"),
		DaemonSocket: filepath.Join(runtimeDir, "codock.sock"),
	}
}
