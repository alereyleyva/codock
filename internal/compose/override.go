package compose

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"go.yaml.in/yaml/v3"
)

const (
	LabelManaged      = "dev.codock.managed"
	LabelInstallation = "dev.codock.installation"
	LabelEnvironment  = "dev.codock.environment"
	LabelGeneration   = "dev.codock.generation"
	LabelVolumeToken  = "dev.codock.volume-token"
)

type ManagedPort struct {
	Service     string
	Target      int
	Protocol    string
	Mode        string
	Name        string
	AppProtocol string
}

type OverrideOptions struct {
	InstallationID string
	EnvironmentID  string
	Generation     int64
	ManagedPorts   []ManagedPort
	VolumeTokens   map[string]string
}

type GeneratedOverride struct {
	Content []byte
	Digest  [sha256.Size]byte
}

type ArtifactOptions struct {
	ID            domain.ID
	EnvironmentID domain.ID
	Path          string
	Generation    int64
	CreatedAt     time.Time
}

type ArtifactRecorder interface {
	CreateGeneratedArtifact(context.Context, domain.GeneratedArtifact) error
}

func GenerateOverride(model *Model, options OverrideOptions) (GeneratedOverride, error) {
	if model == nil || model.Data == nil || options.InstallationID == "" || options.EnvironmentID == "" || options.Generation < 0 {
		return GeneratedOverride{}, errorsInvalidOverride("model, ownership IDs, and non-negative generation are required")
	}
	services, _ := model.Data["services"].(map[string]any)
	portsByService := make(map[string][]ManagedPort)
	for _, port := range options.ManagedPorts {
		if port.Service == "" || port.Target < 1 || port.Target > 65535 {
			return GeneratedOverride{}, errorsInvalidOverride("managed port service and target are required")
		}
		if port.Protocol == "" {
			port.Protocol = "tcp"
		}
		portsByService[port.Service] = append(portsByService[port.Service], port)
	}

	root := mappingNode()
	serviceOverrides := mappingNode()
	appendMap(root, "services", serviceOverrides)
	serviceNames := sortedKeys(services)
	for _, serviceName := range serviceNames {
		service, ok := services[serviceName].(map[string]any)
		if !ok {
			return GeneratedOverride{}, errorsInvalidOverride(fmt.Sprintf("service %q is not canonical", serviceName))
		}
		override := mappingNode()
		appendMap(serviceOverrides, serviceName, override)
		appendMap(override, "labels", stringMapNode(map[string]string{
			LabelEnvironment:  options.EnvironmentID,
			LabelGeneration:   strconv.FormatInt(options.Generation, 10),
			LabelInstallation: options.InstallationID,
			LabelManaged:      "true",
		}))
		managed := portsByService[serviceName]
		if len(managed) == 0 {
			continue
		}
		portNode, err := replacementPorts(service["ports"], managed)
		if err != nil {
			return GeneratedOverride{}, fmt.Errorf("service %q: %w", serviceName, err)
		}
		portNode.Tag = "!override"
		appendMap(override, "ports", portNode)
	}
	for serviceName := range portsByService {
		if _, exists := services[serviceName]; !exists {
			return GeneratedOverride{}, errorsInvalidOverride(fmt.Sprintf("managed service %q does not exist", serviceName))
		}
	}
	networks, _ := model.Data["networks"].(map[string]any)
	if len(networks) > 0 {
		networkOverrides := mappingNode()
		appendMap(root, "networks", networkOverrides)
		for _, name := range sortedKeys(networks) {
			network, _ := networks[name].(map[string]any)
			external, _ := network["external"].(bool)
			if external {
				continue
			}
			override := mappingNode()
			appendMap(networkOverrides, name, override)
			appendMap(override, "labels", stringMapNode(map[string]string{
				LabelEnvironment:  options.EnvironmentID,
				LabelGeneration:   strconv.FormatInt(options.Generation, 10),
				LabelInstallation: options.InstallationID,
				LabelManaged:      "true",
			}))
		}
	}

	if len(options.VolumeTokens) > 0 {
		volumes, _ := model.Data["volumes"].(map[string]any)
		volumeOverrides := mappingNode()
		appendMap(root, "volumes", volumeOverrides)
		volumeNames := make([]string, 0, len(options.VolumeTokens))
		for name := range options.VolumeTokens {
			volumeNames = append(volumeNames, name)
		}
		sort.Strings(volumeNames)
		for _, name := range volumeNames {
			if _, exists := volumes[name]; !exists {
				return GeneratedOverride{}, errorsInvalidOverride(fmt.Sprintf("volume %q does not exist", name))
			}
			volume := mappingNode()
			appendMap(volumeOverrides, name, volume)
			appendMap(volume, "labels", stringMapNode(map[string]string{
				LabelEnvironment:  options.EnvironmentID,
				LabelInstallation: options.InstallationID,
				LabelVolumeToken:  options.VolumeTokens[name],
			}))
		}
	}

	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	err := encoder.Encode(root)
	if err != nil {
		return GeneratedOverride{}, fmt.Errorf("encode Compose override: %w", err)
	}
	content := encoded.Bytes()
	return GeneratedOverride{Content: content, Digest: sha256.Sum256(content)}, nil
}

func replacementPorts(raw any, managed []ManagedPort) (*yaml.Node, error) {
	original, _ := raw.([]any)
	replacements := make([]map[string]any, len(managed))
	for index, port := range managed {
		replacements[index] = map[string]any{
			"target":   port.Target,
			"host_ip":  "127.0.0.1",
			"protocol": port.Protocol,
		}
		copyOptionalPortFields(replacements[index], map[string]any{
			"mode": port.Mode, "name": port.Name, "app_protocol": port.AppProtocol,
		})
	}
	kept := make([]map[string]any, 0, len(original)+len(managed))
	for _, rawPort := range original {
		port, ok := rawPort.(map[string]any)
		if !ok {
			return nil, errorsInvalidOverride("port is not canonical long syntax")
		}
		target, _ := integerValue(port["target"])
		protocol, _ := port["protocol"].(string)
		if protocol == "" {
			protocol = "tcp"
		}
		matched := false
		for index, requested := range managed {
			if target == requested.Target && protocol == requested.Protocol {
				copyOptionalPortFields(replacements[index], port)
				matched = true
				break
			}
		}
		if !matched {
			kept = append(kept, port)
		}
	}
	kept = append(kept, replacements...)
	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, port := range kept {
		sequence.Content = append(sequence.Content, portNode(port))
	}
	return sequence, nil
}

func copyOptionalPortFields(destination, source map[string]any) {
	for _, field := range []string{"mode", "name", "app_protocol"} {
		if value, ok := source[field].(string); ok && value != "" {
			destination[field] = value
		}
	}
}

func portNode(port map[string]any) *yaml.Node {
	node := mappingNode()
	for _, field := range []string{"target", "published", "host_ip", "protocol", "mode", "name", "app_protocol"} {
		value, exists := port[field]
		if !exists || value == nil || value == "" {
			continue
		}
		var valueNode *yaml.Node
		if field == "target" {
			target, _ := integerValue(value)
			valueNode = scalarNode("!!int", strconv.Itoa(target))
		} else {
			valueNode = scalarNode("!!str", fmt.Sprint(value))
		}
		appendMap(node, field, valueNode)
	}
	return node
}

func WriteOverride(ctx context.Context, generated GeneratedOverride, options ArtifactOptions, recorder ArtifactRecorder) (domain.GeneratedArtifact, error) {
	if generated.Digest == ([sha256.Size]byte{}) {
		generated.Digest = sha256.Sum256(generated.Content)
	}
	artifact := domain.GeneratedArtifact{
		ID: options.ID, EnvironmentID: options.EnvironmentID, Kind: domain.GeneratedArtifactKindComposeOverride,
		Path: options.Path, ContentDigest: generated.Digest[:], Generation: options.Generation, CreatedAt: options.CreatedAt,
	}
	if err := artifact.Validate(); err != nil {
		return domain.GeneratedArtifact{}, err
	}
	if recorder == nil {
		return domain.GeneratedArtifact{}, errorsInvalidOverride("artifact recorder is required")
	}
	if err := os.MkdirAll(filepath.Dir(options.Path), 0o700); err != nil {
		return domain.GeneratedArtifact{}, fmt.Errorf("create generated artifact directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(options.Path), ".compose-override-*")
	if err != nil {
		return domain.GeneratedArtifact{}, fmt.Errorf("create generated override: %w", err)
	}
	temporaryPath := temporary.Name()
	keep := false
	defer func() {
		_ = temporary.Close()
		if !keep {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		return domain.GeneratedArtifact{}, err
	}
	if _, err := temporary.Write(generated.Content); err != nil {
		return domain.GeneratedArtifact{}, err
	}
	if err := temporary.Sync(); err != nil {
		return domain.GeneratedArtifact{}, err
	}
	if err := temporary.Close(); err != nil {
		return domain.GeneratedArtifact{}, err
	}
	if err := os.Rename(temporaryPath, options.Path); err != nil {
		return domain.GeneratedArtifact{}, err
	}
	keep = true
	if err := recorder.CreateGeneratedArtifact(ctx, artifact); err != nil {
		_ = os.Remove(options.Path)
		return domain.GeneratedArtifact{}, fmt.Errorf("record generated override: %w", err)
	}
	return artifact, nil
}

func mappingNode() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
}

func scalarNode(tag, value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
}

func appendMap(mapping *yaml.Node, key string, value *yaml.Node) {
	mapping.Content = append(mapping.Content, scalarNode("!!str", key), value)
}

func stringMapNode(values map[string]string) *yaml.Node {
	node := mappingNode()
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		appendMap(node, key, scalarNode("!!str", values[key]))
	}
	return node
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func errorsInvalidOverride(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalidModel, message)
}
