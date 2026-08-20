package contract_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alereyleyva/codock/internal/manifest"
	"github.com/dlclark/regexp2"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

type ecmaRegexp regexp2.Regexp

func (expression *ecmaRegexp) MatchString(value string) bool {
	matched, err := (*regexp2.Regexp)(expression).MatchString(value)
	return err == nil && matched
}

func (expression *ecmaRegexp) String() string {
	return (*regexp2.Regexp)(expression).String()
}

func compileECMARegexp(pattern string) (jsonschema.Regexp, error) {
	expression, err := regexp2.Compile(pattern, regexp2.ECMAScript)
	if err != nil {
		return nil, err
	}
	return (*ecmaRegexp)(expression), nil
}

func TestManifestYAMLAndJSONSchemaParity(t *testing.T) {
	schema := compileManifestSchema(t)
	tests := []struct {
		name  string
		yaml  string
		json  string
		valid bool
	}{
		{
			name:  "minimal HTTP manifest",
			yaml:  "version: 1\nproject: payments\nendpoints:\n  web:\n    service: frontend\n    kind: http\n    target_port: 3000\n",
			json:  `{"version":1,"project":"payments","endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
			valid: true,
		},
		{
			name:  "TCP endpoint and ordered Compose files",
			yaml:  "version: 1\nproject: payments\ncompose:\n  files: [compose.yaml, compose.dev.yaml]\nendpoints:\n  db:\n    service: postgres\n    kind: tcp\n    target_port: 5432\n    public_port: 15432\n    scheme: postgresql\n",
			json:  `{"version":1,"project":"payments","compose":{"files":["compose.yaml","compose.dev.yaml"]},"endpoints":{"db":{"service":"postgres","kind":"tcp","target_port":5432,"public_port":15432,"scheme":"postgresql"}}}`,
			valid: true,
		},
		{
			name: "unknown top-level field",
			yaml: "version: 1\nproject: payments\ncommand: whoami\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","command":"whoami","endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "unknown endpoint field",
			yaml: "version: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000, public_port: 80}\n",
			json: `{"version":1,"project":"payments","endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000,"public_port":80}}}`,
		},
		{
			name: "invalid project slug",
			yaml: "version: 1\nproject: Payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"Payments","endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "non-string project",
			yaml: "version: 1\nproject: 123\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":123,"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "invalid endpoint slug",
			yaml: "version: 1\nproject: payments\nendpoints:\n  -web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","endpoints":{"-web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "port below range",
			yaml: "version: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 0}\n",
			json: `{"version":1,"project":"payments","endpoints":{"web":{"service":"frontend","kind":"http","target_port":0}}}`,
		},
		{
			name: "port above range",
			yaml: "version: 1\nproject: payments\nendpoints:\n  db: {service: postgres, kind: tcp, target_port: 5432, public_port: 65536}\n",
			json: `{"version":1,"project":"payments","endpoints":{"db":{"service":"postgres","kind":"tcp","target_port":5432,"public_port":65536}}}`,
		},
		{
			name: "unsupported endpoint kind",
			yaml: "version: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: https, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","endpoints":{"web":{"service":"frontend","kind":"https","target_port":3000}}}`,
		},
		{
			name: "empty TCP scheme",
			yaml: "version: 1\nproject: payments\nendpoints:\n  db: {service: postgres, kind: tcp, target_port: 5432, scheme: ''}\n",
			json: `{"version":1,"project":"payments","endpoints":{"db":{"service":"postgres","kind":"tcp","target_port":5432,"scheme":""}}}`,
		},
		{
			name: "empty Compose files",
			yaml: "version: 1\nproject: payments\ncompose:\n  files: []\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","compose":{"files":[]},"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "non-string Compose file",
			yaml: "version: 1\nproject: payments\ncompose:\n  files: [123]\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","compose":{"files":[123]},"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "duplicate Compose file",
			yaml: "version: 1\nproject: payments\ncompose:\n  files: [compose.yaml, compose.yaml]\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","compose":{"files":["compose.yaml","compose.yaml"]},"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "absolute Compose file",
			yaml: "version: 1\nproject: payments\ncompose:\n  files: [/tmp/compose.yaml]\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","compose":{"files":["/tmp/compose.yaml"]},"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "parent Compose path",
			yaml: "version: 1\nproject: payments\ncompose:\n  files: [config/../compose.yaml]\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","compose":{"files":["config/../compose.yaml"]},"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
		{
			name: "dynamic Compose path",
			yaml: "version: 1\nproject: payments\ncompose:\n  files: ['${COMPOSE_FILE}']\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
			json: `{"version":1,"project":"payments","compose":{"files":["${COMPOSE_FILE}"]},"endpoints":{"web":{"service":"frontend","kind":"http","target_port":3000}}}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, yamlErr := manifest.Parse([]byte(test.yaml))
			var instance any
			if err := json.Unmarshal([]byte(test.json), &instance); err != nil {
				t.Fatalf("decode JSON fixture: %v", err)
			}
			schemaErr := schema.Validate(instance)
			if (yamlErr == nil) != test.valid {
				t.Fatalf("YAML valid = %t, want %t; error = %v", yamlErr == nil, test.valid, yamlErr)
			}
			if (schemaErr == nil) != test.valid {
				t.Fatalf("JSON Schema valid = %t, want %t; error = %v", schemaErr == nil, test.valid, schemaErr)
			}
		})
	}
}

func TestManifestRejectsDuplicateKeys(t *testing.T) {
	fixtures := map[string]string{
		"top level": "version: 1\nversion: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n",
		"endpoint":  "version: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n  web: {service: other, kind: http, target_port: 4000}\n",
		"field":     "version: 1\nproject: payments\nendpoints:\n  web:\n    service: frontend\n    service: other\n    kind: http\n    target_port: 3000\n",
	}
	for name, fixture := range fixtures {
		t.Run(name, func(t *testing.T) {
			if _, err := manifest.Parse([]byte(fixture)); err == nil {
				t.Fatal("duplicate key was accepted")
			}
		})
	}
}

func TestManifestAppliesEndpointDefaults(t *testing.T) {
	loaded, err := manifest.Parse([]byte("version: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n  db: {service: postgres, kind: tcp, target_port: 5432}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if endpoint := loaded.Endpoints["web"]; endpoint.PublicPort != 80 || endpoint.Scheme != "http" {
		t.Fatalf("HTTP defaults = port %d scheme %q, want 80 and http", endpoint.PublicPort, endpoint.Scheme)
	}
	if endpoint := loaded.Endpoints["db"]; endpoint.PublicPort != 5432 || endpoint.Scheme != "" {
		t.Fatalf("TCP defaults = port %d scheme %q, want 5432 and empty", endpoint.PublicPort, endpoint.Scheme)
	}
}

func compileManifestSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join("..", "..", "schema", "codock-v1.schema.json"))
	if err != nil {
		t.Fatalf("read manifest schema: %v", err)
	}
	var document any
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatalf("decode manifest schema: %v", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseRegexpEngine(compileECMARegexp)
	if err := compiler.AddResource("codock-v1.schema.json", document); err != nil {
		t.Fatalf("add manifest schema: %v", err)
	}
	compiled, err := compiler.Compile("codock-v1.schema.json")
	if err != nil {
		t.Fatalf("compile manifest schema: %v", err)
	}
	return compiled
}
