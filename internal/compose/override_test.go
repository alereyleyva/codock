package compose

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestGenerateOverrideGolden(t *testing.T) {
	model := &Model{Data: map[string]any{
		"services": map[string]any{
			"api": map[string]any{
				"ports": []any{
					map[string]any{"target": float64(8080), "published": "18080", "host_ip": "0.0.0.0", "protocol": "tcp", "mode": "ingress"},
					map[string]any{"target": float64(9090), "published": "19090", "host_ip": "127.0.0.1", "protocol": "tcp", "mode": "host"},
				},
			},
		},
		"volumes": map[string]any{"data": map[string]any{}},
	}}
	generated, err := GenerateOverride(model, OverrideOptions{
		InstallationID: "installation-1",
		EnvironmentID:  "environment-1",
		Generation:     7,
		ManagedPorts:   []ManagedPort{{Service: "api", Target: 8080, Protocol: "tcp"}},
		VolumeTokens:   map[string]string{"data": "volume-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "override.golden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(generated.Content) != string(want) {
		t.Fatalf("override mismatch\n--- got\n%s--- want\n%s", generated.Content, want)
	}
}

func TestWriteOverrideRecordsGeneratedArtifact(t *testing.T) {
	generated := GeneratedOverride{Content: []byte("services: {}\n")}
	recorder := &artifactRecorder{}
	path := filepath.Join(t.TempDir(), "compose.override.yaml")
	createdAt := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	artifact, err := WriteOverride(context.Background(), generated, ArtifactOptions{
		ID: "artifact-1", EnvironmentID: "environment-1", Path: path, Generation: 3, CreatedAt: createdAt,
	}, recorder)
	if err != nil {
		t.Fatal(err)
	}
	if recorder.artifact.ID != artifact.ID || artifact.Kind != domain.GeneratedArtifactKindComposeOverride || len(artifact.ContentDigest) == 0 {
		t.Fatalf("recorded artifact = %+v", recorder.artifact)
	}
}

type artifactRecorder struct {
	artifact domain.GeneratedArtifact
}

func (recorder *artifactRecorder) CreateGeneratedArtifact(_ context.Context, artifact domain.GeneratedArtifact) error {
	recorder.artifact = artifact
	return nil
}
