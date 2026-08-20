package manifest

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const MaxManifestBytes = 1 << 20

type Manifest struct {
	Version   int
	Project   string
	Compose   *Compose
	Endpoints map[string]Endpoint
}

type Compose struct {
	Files []string
}

type EndpointKind string

const (
	EndpointKindHTTP EndpointKind = "http"
	EndpointKindTCP  EndpointKind = "tcp"
)

type Endpoint struct {
	Service    string
	Kind       EndpointKind
	TargetPort int
	PublicPort int
	Scheme     string
}

type rawManifest struct {
	Version   strictInt              `yaml:"version"`
	Project   strictString           `yaml:"project"`
	Compose   *rawCompose            `yaml:"compose,omitempty"`
	Endpoints map[string]rawEndpoint `yaml:"endpoints"`
}

type rawCompose struct {
	Files []strictString `yaml:"files"`
}

type rawEndpoint struct {
	Service    strictString  `yaml:"service"`
	Kind       strictString  `yaml:"kind"`
	TargetPort strictInt     `yaml:"target_port"`
	PublicPort *strictInt    `yaml:"public_port,omitempty"`
	Scheme     *strictString `yaml:"scheme,omitempty"`
}

type strictString string

type strictInt int

func Load(path string) (Manifest, error) {
	loaded, _, err := LoadSnapshot(path)
	return loaded, err
}

func LoadSnapshot(path string) (Manifest, [sha256.Size]byte, error) {
	contents, err := readManifestFile(path)
	if err != nil {
		return Manifest{}, [sha256.Size]byte{}, fmt.Errorf("read manifest %q: %w", path, err)
	}
	loaded, err := Parse(contents)
	if err != nil {
		return Manifest{}, [sha256.Size]byte{}, fmt.Errorf("load manifest %q: %w", path, err)
	}
	return loaded, sha256.Sum256(contents), nil
}

func Parse(contents []byte) (Manifest, error) {
	if len(contents) > MaxManifestBytes {
		return Manifest{}, fmt.Errorf("manifest exceeds the %d-byte limit", MaxManifestBytes)
	}
	if err := validateText(contents); err != nil {
		return Manifest{}, err
	}
	if err := validateYAMLStructure(contents); err != nil {
		return Manifest{}, structureProblem(err)
	}

	var decoded rawManifest
	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	decoder.KnownFields(true)
	if err := decoder.Decode(&decoded); err != nil {
		return Manifest{}, decodeProblem(err)
	}
	if err := rejectTrailingDocument(decoder); err != nil {
		return Manifest{}, structureProblem(err)
	}
	if err := validateRaw(decoded); err != nil {
		return Manifest{}, err
	}

	loaded := decoded.withDefaults()
	if err := Validate(loaded); err != nil {
		return Manifest{}, err
	}
	return loaded, nil
}

func (decoded rawManifest) withDefaults() Manifest {
	loaded := Manifest{
		Version:   int(decoded.Version),
		Project:   string(decoded.Project),
		Endpoints: make(map[string]Endpoint, len(decoded.Endpoints)),
	}
	if decoded.Compose != nil {
		loaded.Compose = &Compose{Files: make([]string, len(decoded.Compose.Files))}
		for index, path := range decoded.Compose.Files {
			loaded.Compose.Files[index] = string(path)
		}
	}
	for name, raw := range decoded.Endpoints {
		endpoint := Endpoint{
			Service:    string(raw.Service),
			Kind:       EndpointKind(raw.Kind),
			TargetPort: int(raw.TargetPort),
			PublicPort: int(raw.TargetPort),
		}
		if raw.PublicPort != nil {
			endpoint.PublicPort = int(*raw.PublicPort)
		}
		if raw.Scheme != nil {
			endpoint.Scheme = string(*raw.Scheme)
		}
		if endpoint.Kind == EndpointKindHTTP {
			endpoint.PublicPort = 80
			endpoint.Scheme = "http"
		}
		loaded.Endpoints[name] = endpoint
	}
	return loaded
}

func (value *strictString) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return fmt.Errorf("expected string, got %s", node.ShortTag())
	}
	*value = strictString(node.Value)
	return nil
}

func (value *strictInt) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!int" {
		return fmt.Errorf("expected integer, got %s", node.ShortTag())
	}
	var decoded int
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*value = strictInt(decoded)
	return nil
}

func validateText(contents []byte) error {
	if !utf8.Valid(contents) {
		return errors.New("manifest must contain valid UTF-8")
	}
	for _, character := range string(contents) {
		if unicode.IsControl(character) && character != '\n' && character != '\r' && character != '\t' {
			return fmt.Errorf("manifest contains control character U+%04X", character)
		}
	}
	return nil
}

func validateYAMLStructure(contents []byte) error {
	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return fmt.Errorf("parse manifest YAML: %w", err)
	}
	if len(document.Content) == 0 {
		return errors.New("manifest must contain one YAML document")
	}
	if err := validateNode(document.Content[0], "manifest"); err != nil {
		return err
	}
	return rejectTrailingDocument(decoder)
}

func validateNode(node *yaml.Node, path string) error {
	if node.Kind == yaml.AliasNode {
		return fmt.Errorf("%s uses a YAML alias; aliases are not supported", path)
	}
	switch node.Kind {
	case yaml.MappingNode:
		seen := make(map[string]struct{}, len(node.Content)/2)
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return fmt.Errorf("%s contains a non-string key", path)
			}
			if _, exists := seen[key.Value]; exists {
				return fmt.Errorf("%s contains duplicate key %q", path, key.Value)
			}
			seen[key.Value] = struct{}{}
			if err := validateNode(node.Content[index+1], path+"."+key.Value); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for index, child := range node.Content {
			if err := validateNode(child, fmt.Sprintf("%s[%d]", path, index)); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		if node.Tag != "!!str" && node.Tag != "!!int" {
			return fmt.Errorf("%s uses unsupported YAML type %q", path, node.Tag)
		}
	default:
		return fmt.Errorf("%s uses unsupported YAML syntax", path)
	}
	return nil
}

func rejectTrailingDocument(decoder *yaml.Decoder) error {
	var trailing yaml.Node
	err := decoder.Decode(&trailing)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("parse trailing YAML: %w", err)
	}
	return errors.New("manifest must contain exactly one YAML document")
}
