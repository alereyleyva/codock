package manifest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const ManifestName = "codock.yaml"

var ErrManifestNotFound = errors.New("codock.yaml not found")

type Discovery struct {
	RootPath     string
	ManifestPath string
}

func Discover(startDirectory string) (Discovery, error) {
	absoluteStart, err := filepath.Abs(startDirectory)
	if err != nil {
		return Discovery{}, fmt.Errorf("resolve starting directory: %w", err)
	}
	canonicalStart, err := filepath.EvalSymlinks(absoluteStart)
	if err != nil {
		return Discovery{}, fmt.Errorf("resolve starting directory %q: %w", startDirectory, err)
	}
	info, err := os.Stat(canonicalStart)
	if err != nil {
		return Discovery{}, fmt.Errorf("inspect starting directory %q: %w", canonicalStart, err)
	}
	if !info.IsDir() {
		return Discovery{}, fmt.Errorf("starting path %q is not a directory", canonicalStart)
	}

	for directory := canonicalStart; ; directory = filepath.Dir(directory) {
		manifestPath := filepath.Join(directory, ManifestName)
		manifestInfo, err := os.Lstat(manifestPath)
		switch {
		case err == nil && manifestInfo.Mode().IsRegular():
			return Discovery{RootPath: directory, ManifestPath: manifestPath}, nil
		case err == nil:
			return Discovery{}, fmt.Errorf("manifest %q is not a regular file", manifestPath)
		case !errors.Is(err, os.ErrNotExist):
			return Discovery{}, fmt.Errorf("inspect manifest %q: %w", manifestPath, err)
		}

		parent := filepath.Dir(directory)
		if parent == directory {
			return Discovery{}, fmt.Errorf("%w from %q", ErrManifestNotFound, canonicalStart)
		}
	}
}
