package manifest

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	seeds := [][]byte{
		[]byte("version: 1\nproject: payments\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n"),
		[]byte("version: [\n"),
		[]byte("version: 1\nproject: payments\nendpoints:\n  web: &web {service: frontend, kind: http, target_port: 3000}\n  api: *web\n"),
		[]byte("version: 1\nproject: payments\nproject: other\nendpoints: {}\n"),
		[]byte("version: 1\nproject: pay\x00ments\nendpoints: {}\n"),
		[]byte("version: !!go/object:os.system [whoami]\n"),
		[]byte("version: 999999999999999999999999999999999999999999999999999999999999999\nproject: payments\nendpoints: {}\n"),
		[]byte("version: 1\nproject: payments; touch /tmp/codock-fuzz\nendpoints: {}\n"),
		[]byte(strings.Repeat("x", MaxManifestBytes+1)),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input []byte) {
		loaded, err := Parse(input)
		if err != nil {
			return
		}
		if err := Validate(loaded); err != nil {
			t.Fatalf("Parse returned an invalid manifest: %v", err)
		}
		for name, endpoint := range loaded.Endpoints {
			if endpoint.PublicPort < 1 || endpoint.PublicPort > 65535 {
				t.Fatalf("endpoint %q has invalid defaulted public port %d", name, endpoint.PublicPort)
			}
		}
	})
}

func TestParseRejectsUnsafeYAMLFeatures(t *testing.T) {
	fixtures := map[string][]byte{
		"oversized":         []byte(strings.Repeat("x", MaxManifestBytes+1)),
		"control character": []byte("version: 1\nproject: pay\x01ments\nendpoints: {}\n"),
		"alias":             []byte("version: 1\nproject: payments\nendpoints:\n  web: &web {service: frontend, kind: http, target_port: 3000}\n  api: *web\n"),
		"duplicate key":     []byte("version: 1\nproject: payments\nproject: other\nendpoints: {}\n"),
		"hostile tag":       []byte("version: !!go/object:os.system [whoami]\nproject: payments\nendpoints: {}\n"),
	}
	for name, fixture := range fixtures {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(fixture); err == nil {
				t.Fatal("unsafe YAML was accepted")
			}
		})
	}
}
