package compose

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

const MaxControlFileBytes = 8 << 20

var (
	ErrControlPath   = errors.New("invalid Compose control path")
	ErrSourceChanged = errors.New("Compose source changed during capture")
)

type SourceKind string

const (
	SourceCompose SourceKind = "compose"
	SourceEnv     SourceKind = "env"
	SourceConfig  SourceKind = "config"
	SourceSecret  SourceKind = "secret"
)

type Source struct {
	Path   string
	Kind   SourceKind
	Data   []byte
	Digest [sha256.Size]byte
}

type CaptureOptions struct {
	ComposeFiles []string
	EnvFiles     []string
}

type ControlGraph struct {
	Root               string
	ComposeFiles       []string
	InterpolationFiles []string
	Sources            map[string]*Source
	rootDescriptor     int
	rootDescriptorOpen bool
}

func CaptureControlGraph(projectRoot string, options CaptureOptions) (*ControlGraph, error) {
	root, err := canonicalRoot(projectRoot)
	if err != nil {
		return nil, err
	}
	if len(options.ComposeFiles) == 0 {
		return nil, fmt.Errorf("%w: at least one Compose file is required", ErrControlPath)
	}
	rootDescriptor, err := openProjectRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open project root: %w", err)
	}

	graph := &ControlGraph{
		Root:               root,
		ComposeFiles:       make([]string, 0, len(options.ComposeFiles)),
		InterpolationFiles: make([]string, 0, len(options.EnvFiles)),
		Sources:            make(map[string]*Source),
		rootDescriptor:     rootDescriptor,
		rootDescriptorOpen: true,
	}
	for _, path := range options.ComposeFiles {
		relative, normalizeErr := normalizeControlPath("", path)
		if normalizeErr != nil {
			graph.Close()
			return nil, normalizeErr
		}
		graph.ComposeFiles = append(graph.ComposeFiles, relative)
	}
	for _, path := range options.EnvFiles {
		relative, normalizeErr := normalizeControlPath("", path)
		if normalizeErr != nil {
			graph.Close()
			return nil, normalizeErr
		}
		graph.InterpolationFiles = append(graph.InterpolationFiles, relative)
		if captureErr := graph.capture(relative, SourceEnv); captureErr != nil {
			graph.Close()
			return nil, captureErr
		}
	}
	if len(options.EnvFiles) == 0 {
		captured, captureErr := graph.captureOptional(".env", SourceEnv)
		if captureErr != nil {
			graph.Close()
			return nil, captureErr
		}
		if captured {
			graph.InterpolationFiles = append(graph.InterpolationFiles, ".env")
		}
	}
	for _, path := range graph.ComposeFiles {
		if captureErr := graph.captureCompose(path); captureErr != nil {
			graph.Close()
			return nil, captureErr
		}
	}
	return graph, nil
}

func canonicalRoot(projectRoot string) (string, error) {
	absolute, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", fmt.Errorf("resolve project root: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve project root: %w", err)
	}
	return canonical, nil
}

func (graph *ControlGraph) captureCompose(relativePath string) error {
	if source, exists := graph.Sources[relativePath]; exists {
		if source.Kind != SourceCompose {
			return fmt.Errorf("%w: %q has conflicting uses", ErrControlPath, relativePath)
		}
		return nil
	}
	if err := graph.capture(relativePath, SourceCompose); err != nil {
		return err
	}

	var document map[string]any
	if err := yaml.Unmarshal(graph.Sources[relativePath].Data, &document); err != nil {
		return fmt.Errorf("parse Compose control file %q: %w", relativePath, err)
	}
	includeChanged, err := graph.captureIncludes(relativePath, document)
	if err != nil {
		return err
	}
	if includeChanged {
		transformed, err := yaml.Marshal(document)
		if err != nil {
			return fmt.Errorf("encode captured Compose control file %q: %w", relativePath, err)
		}
		clear(graph.Sources[relativePath].Data)
		graph.Sources[relativePath].Data = transformed
	}
	services, _ := document["services"].(map[string]any)
	for serviceName, rawService := range services {
		service, ok := rawService.(map[string]any)
		if !ok {
			continue
		}
		if extends, ok := service["extends"].(map[string]any); ok {
			if file, present := extends["file"]; present {
				path, scalarErr := staticScalarPath(file)
				if scalarErr != nil {
					return fmt.Errorf("service %q extends.file: %w", serviceName, scalarErr)
				}
				resolved, resolveErr := normalizeControlPath(filepath.Dir(relativePath), path)
				if resolveErr != nil {
					return fmt.Errorf("service %q extends.file: %w", serviceName, resolveErr)
				}
				if err := graph.captureCompose(resolved); err != nil {
					return err
				}
			}
		}
		if err := graph.captureEnvValue(relativePath, service["env_file"]); err != nil {
			return fmt.Errorf("service %q env_file: %w", serviceName, err)
		}
	}
	return nil
}

func (graph *ControlGraph) captureIncludes(declaringPath string, document map[string]any) (bool, error) {
	raw := document["include"]
	if raw == nil {
		return false, nil
	}
	entries, ok := raw.([]any)
	if !ok {
		entries = []any{raw}
	}
	changed := false
	for index, rawEntry := range entries {
		switch entry := rawEntry.(type) {
		case string:
			resolved, err := normalizeControlPath(filepath.Dir(declaringPath), entry)
			if err != nil {
				return false, fmt.Errorf("include: %w", err)
			}
			capturedEnv, err := graph.captureOptional(filepath.Join(filepath.Dir(resolved), ".env"), SourceEnv)
			if err != nil {
				return false, err
			}
			if capturedEnv {
				envPath, err := filepath.Rel(filepath.Dir(declaringPath), filepath.Join(filepath.Dir(resolved), ".env"))
				if err != nil {
					return false, err
				}
				entries[index] = map[string]any{"path": entry, "env_file": envPath}
				changed = true
			}
			if err := graph.captureCompose(resolved); err != nil {
				return false, err
			}
		case map[string]any:
			projectDirectory := ""
			if directory, exists := entry["project_directory"]; exists {
				path, err := staticScalarPath(directory)
				if err != nil {
					return false, fmt.Errorf("include project_directory: %w", err)
				}
				resolved, err := normalizeControlPath(filepath.Dir(declaringPath), path)
				if err != nil {
					return false, fmt.Errorf("include project_directory: %w", err)
				}
				if err := validateDirectoryBeneath(graph.rootDescriptor, resolved); err != nil {
					return false, fmt.Errorf("%w: include project_directory %q: %v", ErrControlPath, resolved, err)
				}
				projectDirectory = resolved
			}
			paths, err := staticPathList(entry["path"])
			if err != nil {
				return false, fmt.Errorf("include path: %w", err)
			}
			for _, path := range paths {
				resolved, err := normalizeControlPath(filepath.Dir(declaringPath), path)
				if err != nil {
					return false, fmt.Errorf("include path: %w", err)
				}
				if err := graph.captureCompose(resolved); err != nil {
					return false, err
				}
				if projectDirectory == "" {
					projectDirectory = filepath.Dir(resolved)
				}
			}
			if entry["env_file"] != nil {
				if err := graph.captureEnvValue(declaringPath, entry["env_file"]); err != nil {
					return false, fmt.Errorf("include env_file: %w", err)
				}
			} else {
				capturedEnv, err := graph.captureOptional(filepath.Join(projectDirectory, ".env"), SourceEnv)
				if err != nil {
					return false, err
				}
				if capturedEnv {
					envPath, err := filepath.Rel(filepath.Dir(declaringPath), filepath.Join(projectDirectory, ".env"))
					if err != nil {
						return false, err
					}
					entry["env_file"] = envPath
					changed = true
				}
			}
		default:
			return false, fmt.Errorf("%w: include entry must be a static path or object", ErrControlPath)
		}
	}
	if changed {
		if _, wasList := raw.([]any); wasList {
			document["include"] = entries
		} else {
			document["include"] = entries[0]
		}
	}
	return changed, nil
}

func (graph *ControlGraph) captureEnvValue(declaringPath string, raw any) error {
	if raw == nil {
		return nil
	}
	values, ok := raw.([]any)
	if !ok {
		values = []any{raw}
	}
	for _, value := range values {
		if object, ok := value.(map[string]any); ok {
			value = object["path"]
		}
		path, err := staticScalarPath(value)
		if err != nil {
			return err
		}
		resolved, err := normalizeControlPath(filepath.Dir(declaringPath), path)
		if err != nil {
			return err
		}
		if err := graph.capture(resolved, SourceEnv); err != nil {
			return err
		}
	}
	return nil
}

func (graph *ControlGraph) capture(relativePath string, kind SourceKind) error {
	if graph == nil || !graph.rootDescriptorOpen {
		return fmt.Errorf("%w: project root is closed", ErrControlPath)
	}
	if source, exists := graph.Sources[relativePath]; exists {
		if source.Kind != kind && source.Kind != SourceEnv {
			return fmt.Errorf("%w: %q has conflicting uses", ErrControlPath, relativePath)
		}
		return nil
	}
	contents, err := readFileBeneath(graph.rootDescriptor, relativePath, MaxControlFileBytes)
	if err != nil {
		return fmt.Errorf("%w: open %q without following links: %v", ErrControlPath, relativePath, err)
	}
	graph.Sources[relativePath] = &Source{Path: relativePath, Kind: kind, Data: contents, Digest: sha256.Sum256(contents)}
	return nil
}

func (graph *ControlGraph) captureOptional(relativePath string, kind SourceKind) (bool, error) {
	if _, exists := graph.Sources[relativePath]; exists {
		return true, nil
	}
	contents, err := readFileBeneath(graph.rootDescriptor, relativePath, MaxControlFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: open %q without following links: %v", ErrControlPath, relativePath, err)
	}
	graph.Sources[relativePath] = &Source{Path: relativePath, Kind: kind, Data: contents, Digest: sha256.Sum256(contents)}
	return true, nil
}

func (graph *ControlGraph) captureRuntime(relativePath string, kind SourceKind) (*Source, error) {
	if err := graph.capture(relativePath, kind); err != nil {
		return nil, err
	}
	return graph.Sources[relativePath], nil
}

func (graph *ControlGraph) Verify() error {
	if graph == nil || !graph.rootDescriptorOpen {
		return fmt.Errorf("%w: project root is closed", ErrSourceChanged)
	}
	matches, err := projectRootMatches(graph.rootDescriptor, graph.Root)
	if err != nil || !matches {
		return fmt.Errorf("%w: project root identity changed", ErrSourceChanged)
	}
	for path, source := range graph.Sources {
		contents, err := readFileBeneath(graph.rootDescriptor, path, MaxControlFileBytes)
		if err != nil {
			return fmt.Errorf("%w: reopen %q: %v", ErrSourceChanged, path, err)
		}
		digest := sha256.Sum256(contents)
		clear(contents)
		if digest != source.Digest {
			return fmt.Errorf("%w: %q", ErrSourceChanged, path)
		}
	}
	return nil
}

func (graph *ControlGraph) Close() {
	if graph == nil {
		return
	}
	for _, source := range graph.Sources {
		clear(source.Data)
	}
	graph.Sources = nil
	if graph.rootDescriptorOpen {
		_ = closeProjectRoot(graph.rootDescriptor)
		graph.rootDescriptorOpen = false
	}
}

func staticScalarPath(raw any) (string, error) {
	path, ok := raw.(string)
	if !ok || path == "" {
		return "", fmt.Errorf("%w: expected a non-empty static string", ErrControlPath)
	}
	return path, nil
}

func staticPathList(raw any) ([]string, error) {
	if raw == nil {
		return nil, fmt.Errorf("%w: include path is required", ErrControlPath)
	}
	values, ok := raw.([]any)
	if !ok {
		values = []any{raw}
	}
	paths := make([]string, 0, len(values))
	for _, value := range values {
		path, err := staticScalarPath(value)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func normalizeControlPath(base, path string) (string, error) {
	if path == "" || filepath.IsAbs(path) || strings.Contains(path, "$") || strings.Contains(path, "\x00") {
		return "", fmt.Errorf("%w: %q must be a static project-relative path", ErrControlPath, path)
	}
	for _, character := range path {
		if unicode.IsControl(character) {
			return "", fmt.Errorf("%w: %q contains a control character", ErrControlPath, path)
		}
	}
	for _, component := range strings.FieldsFunc(filepath.ToSlash(path), func(character rune) bool { return character == '/' }) {
		if component == ".." {
			return "", fmt.Errorf("%w: %q cannot contain parent traversal", ErrControlPath, path)
		}
	}
	resolved := filepath.Clean(filepath.Join(base, path))
	if resolved == ".." || strings.HasPrefix(resolved, ".."+string(filepath.Separator)) || filepath.IsAbs(resolved) {
		return "", fmt.Errorf("%w: %q escapes the project root", ErrControlPath, path)
	}
	return resolved, nil
}
