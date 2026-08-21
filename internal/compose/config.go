package compose

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alereyleyva/codock/internal/logging"
	"github.com/compose-spec/compose-go/v2/dotenv"
)

const MaxEnvironmentSecretBytes = 128 << 10

var ErrUnsupportedSecret = errors.New("secret cannot be passed through the Compose process environment")

type Model struct {
	Data map[string]any
}

type ConfigRequest struct {
	Graph         *ControlGraph
	ProjectName   string
	Profiles      []string
	DockerContext string
	Environment   map[string]string
	Overrides     []GeneratedOverride
	Executor      Executor
}

type RuntimeModel struct {
	Model       *Model
	Environment map[string]string
	graph       *ControlGraph
}

type ConfigError struct {
	Err    error
	Stderr []byte
}

func (failure *ConfigError) Error() string {
	return fmt.Sprintf("capture canonical Compose model: %v", failure.Err)
}

func (failure *ConfigError) Unwrap() error {
	return failure.Err
}

func (failure *ConfigError) Close() {
	clear(failure.Stderr)
	failure.Stderr = nil
}

func CaptureCanonicalModel(ctx context.Context, request ConfigRequest) (*Model, error) {
	if request.Graph == nil || request.ProjectName == "" {
		return nil, errors.New("Compose graph and project name are required")
	}
	executor := request.Executor
	if executor == nil {
		executor = processExecutor{}
	}
	environment, err := capturedInterpolationEnvironment(request.Graph, request.Environment)
	if err != nil {
		return nil, err
	}
	var namespaceRoot string
	payloads := make(map[string][]byte, len(request.Graph.Sources)+len(request.Overrides))
	for path, source := range request.Graph.Sources {
		payloads[path] = source.Data
	}
	overridePaths := make([]string, len(request.Overrides))
	for index, override := range request.Overrides {
		path := fmt.Sprintf(".codock-generated/override-%03d.yaml", index)
		if _, exists := payloads[path]; exists {
			return nil, fmt.Errorf("generated override path %q collides with a captured source", path)
		}
		payloads[path] = override.Content
		overridePaths[index] = path
	}
	result, err := withStreams(ctx, payloads, func(root string, paths map[string]string) (CommandResult, error) {
		namespaceRoot = root
		arguments := make([]string, 0)
		if request.DockerContext != "" {
			arguments = append(arguments, "--context", request.DockerContext)
		}
		arguments = append(arguments, "compose")
		arguments = append(arguments, "--project-directory", root, "--project-name", request.ProjectName)
		for _, profile := range request.Profiles {
			arguments = append(arguments, "--profile", profile)
		}
		for _, composeFile := range request.Graph.ComposeFiles {
			arguments = append(arguments, "--file", paths[composeFile])
		}
		for _, overridePath := range overridePaths {
			arguments = append(arguments, "--file", paths[overridePath])
		}
		arguments = append(arguments, "config", "--format", "json")
		return executor.Run(ctx, Command{
			Name: "docker",
			Args: arguments,
			Dir:  request.Graph.Root,
			Env:  commandEnvironment(environment),
		})
	})
	defer clear(result.Stdout)
	defer clear(result.Stderr)
	if err != nil {
		return nil, &ConfigError{Err: err, Stderr: []byte(logging.Redact(string(result.Stderr)))}
	}
	if err := request.Graph.Verify(); err != nil {
		return nil, err
	}

	var data map[string]any
	if err := json.Unmarshal(result.Stdout, &data); err != nil {
		return nil, fmt.Errorf("decode canonical Compose model: %w", err)
	}
	remapNamespace(data, namespaceRoot, request.Graph.Root)
	return &Model{Data: data}, nil
}

func capturedInterpolationEnvironment(graph *ControlGraph, values map[string]string) (map[string]string, error) {
	current := make(map[string]string, len(os.Environ())+len(values))
	for _, variable := range os.Environ() {
		name, value, _ := strings.Cut(variable, "=")
		current[name] = value
	}
	for name, value := range values {
		current[name] = value
	}

	parsed := make(map[string]string)
	lookup := func(name string) (string, bool) {
		if value, ok := current[name]; ok {
			return value, true
		}
		value, ok := parsed[name]
		return value, ok
	}
	for _, path := range graph.InterpolationFiles {
		source, ok := graph.Sources[path]
		if !ok || source.Kind != SourceEnv {
			return nil, fmt.Errorf("captured Compose interpolation environment %q is unavailable", path)
		}
		fileValues, err := dotenv.UnmarshalBytesWithLookup(source.Data, lookup)
		if err != nil {
			return nil, fmt.Errorf("parse captured Compose interpolation environment %q", path)
		}
		for name, value := range fileValues {
			parsed[name] = value
		}
	}

	result := make(map[string]string, len(values)+len(parsed))
	for name, value := range values {
		result[name] = value
	}
	for name, value := range parsed {
		if _, exists := current[name]; !exists {
			result[name] = value
		}
	}
	return result, nil
}

func (model *Model) JSON() ([]byte, error) {
	if model == nil || model.Data == nil {
		return nil, errors.New("canonical Compose model is required")
	}
	return json.Marshal(model.Data)
}

func (model *Model) Close() {
	if model == nil {
		return
	}
	clearModel(model.Data)
	model.Data = nil
}

func (model *Model) PrepareRuntime(graph *ControlGraph) (*RuntimeModel, error) {
	if model == nil || graph == nil {
		return nil, errors.New("canonical Compose model and control graph are required")
	}
	copyBytes, err := model.JSON()
	if err != nil {
		return nil, err
	}
	var copied map[string]any
	if err := json.Unmarshal(copyBytes, &copied); err != nil {
		clear(copyBytes)
		return nil, err
	}
	clear(copyBytes)
	runtime := &RuntimeModel{Model: &Model{Data: copied}, Environment: make(map[string]string), graph: graph}
	if err := runtime.replaceFileSources(graph, "configs", SourceConfig); err != nil {
		runtime.Close()
		return nil, err
	}
	if err := runtime.replaceFileSources(graph, "secrets", SourceSecret); err != nil {
		runtime.Close()
		return nil, err
	}
	if err := graph.Verify(); err != nil {
		runtime.Close()
		return nil, err
	}
	return runtime, nil
}

func (runtime *RuntimeModel) replaceFileSources(graph *ControlGraph, section string, kind SourceKind) error {
	definitions, _ := runtime.Model.Data[section].(map[string]any)
	for name, rawDefinition := range definitions {
		definition, ok := rawDefinition.(map[string]any)
		if !ok {
			continue
		}
		file, ok := definition["file"].(string)
		if !ok || file == "" {
			continue
		}
		relative, err := projectRelativeRuntimePath(graph.Root, file)
		if err != nil {
			return fmt.Errorf("%s %q: %w", section, name, err)
		}
		source, err := graph.captureRuntime(relative, kind)
		if err != nil {
			return fmt.Errorf("%s %q: %w", section, name, err)
		}
		delete(definition, "file")
		if kind == SourceConfig {
			definition["content"] = strings.ReplaceAll(string(source.Data), "$", "$$")
			continue
		}
		if len(source.Data) > MaxEnvironmentSecretBytes || bytes.IndexByte(source.Data, 0) >= 0 {
			return fmt.Errorf("%w: %q must contain no NUL byte and be at most %d bytes", ErrUnsupportedSecret, name, MaxEnvironmentSecretBytes)
		}
		variableDigest := sha256.Sum256([]byte(name + "\x00" + relative))
		variable := "CODOCK_SECRET_" + strings.ToUpper(hex.EncodeToString(variableDigest[:12]))
		definition["environment"] = variable
		runtime.Environment[variable] = string(source.Data)
	}
	return nil
}

func projectRelativeRuntimePath(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return normalizeControlPath("", path)
	}
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: runtime source %q escapes the project root", ErrControlPath, path)
	}
	return normalizeControlPath("", relative)
}

func (runtime *RuntimeModel) Close() {
	if runtime == nil {
		return
	}
	for name := range runtime.Environment {
		runtime.Environment[name] = ""
		delete(runtime.Environment, name)
	}
	runtime.Model.Close()
}

func clearModel(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			clearModel(child)
			delete(typed, key)
		}
	case []any:
		for index, child := range typed {
			clearModel(child)
			typed[index] = nil
		}
	case []byte:
		clear(typed)
	}
}

func remapNamespace(value any, namespaceRoot, projectRoot string) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if text, ok := child.(string); ok {
				typed[key] = remapPath(text, namespaceRoot, projectRoot)
				continue
			}
			remapNamespace(child, namespaceRoot, projectRoot)
		}
	case []any:
		for index, child := range typed {
			if text, ok := child.(string); ok {
				typed[index] = remapPath(text, namespaceRoot, projectRoot)
				continue
			}
			remapNamespace(child, namespaceRoot, projectRoot)
		}
	}
}

func remapPath(value, namespaceRoot, projectRoot string) string {
	if value == namespaceRoot {
		return projectRoot
	}
	if strings.HasPrefix(value, namespaceRoot+string(filepath.Separator)) {
		return projectRoot + strings.TrimPrefix(value, namespaceRoot)
	}
	return value
}
