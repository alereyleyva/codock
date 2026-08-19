package reconcile

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestCleanupGeneratedArtifactsVerifiesEveryArtifactBeforeDeleting(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "environment", "first.yaml")
	second := filepath.Join(root, "environment", "second.yaml")
	if err := os.MkdirAll(filepath.Dir(first), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	firstDigest := sha256.Sum256([]byte("first"))
	secondDigest := sha256.Sum256([]byte("second"))
	artifacts := []domain.GeneratedArtifact{
		{ID: "first", EnvironmentID: "environment", Kind: domain.GeneratedArtifactKindComposeOverride, Path: first, ContentDigest: firstDigest[:], Generation: 1, CreatedAt: time.Now()},
		{ID: "second", EnvironmentID: "environment", Kind: domain.GeneratedArtifactKindComposeOverride, Path: second, ContentDigest: secondDigest[:], Generation: 2, CreatedAt: time.Now()},
	}
	if err := CleanupGeneratedArtifacts(root, artifacts); err == nil {
		t.Fatal("CleanupGeneratedArtifacts() error = nil")
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("verified artifact was deleted before complete preflight: %v", err)
	}

	if err := os.WriteFile(second, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CleanupGeneratedArtifacts(root, artifacts); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{first, second} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("artifact %s still exists: %v", path, err)
		}
	}
}
