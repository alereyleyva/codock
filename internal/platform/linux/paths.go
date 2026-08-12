package linux

import "path/filepath"

type Paths struct {
	ConfigDir    string
	StateDir     string
	RuntimeDir   string
	GeneratedDir string
	DaemonSocket string
}

func Resolve(homeDir string, lookupEnv func(string) (string, bool)) Paths {
	configHome := absoluteEnvironmentPath(lookupEnv, "XDG_CONFIG_HOME", filepath.Join(homeDir, ".config"))
	stateHome := absoluteEnvironmentPath(lookupEnv, "XDG_STATE_HOME", filepath.Join(homeDir, ".local", "state"))
	runtimeBase := absoluteEnvironmentPath(lookupEnv, "XDG_RUNTIME_DIR", "")
	stateDir := filepath.Join(stateHome, "codock")
	runtimeDir := filepath.Join(runtimeBase, "codock")
	if runtimeBase == "" {
		runtimeDir = filepath.Join(stateDir, "runtime")
	}
	return Paths{
		ConfigDir:    filepath.Join(configHome, "codock"),
		StateDir:     stateDir,
		RuntimeDir:   runtimeDir,
		GeneratedDir: filepath.Join(stateDir, "generated"),
		DaemonSocket: filepath.Join(runtimeDir, "codock.sock"),
	}
}

func absoluteEnvironmentPath(lookupEnv func(string) (string, bool), name, fallback string) string {
	value, ok := lookupEnv(name)
	if !ok || !filepath.IsAbs(value) {
		return fallback
	}
	return filepath.Clean(value)
}
