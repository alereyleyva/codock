package reconcile

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
)

func CleanupGeneratedArtifacts(generatedRoot string, artifacts []domain.GeneratedArtifact) error {
	if len(artifacts) == 0 {
		return nil
	}
	if !filepath.IsAbs(generatedRoot) || filepath.Clean(generatedRoot) != generatedRoot {
		return errors.New("generated artifact root must be clean and absolute")
	}
	canonicalRoot, err := filepath.EvalSymlinks(generatedRoot)
	if err != nil {
		return err
	}
	for _, artifact := range artifacts {
		if err := artifact.Validate(); err != nil {
			return err
		}
		canonicalArtifact, err := filepath.EvalSymlinks(artifact.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(canonicalRoot, canonicalArtifact)
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return errors.New("generated artifact is outside the managed root")
		}
		info, err := os.Lstat(artifact.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("inspect generated artifact %s: ownership is ambiguous", artifact.Path)
		}
		contents, err := os.ReadFile(artifact.Path)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(contents)
		if !equalDigest(digest[:], artifact.ContentDigest) {
			return fmt.Errorf("generated artifact %s was modified", artifact.Path)
		}
	}
	for _, artifact := range artifacts {
		if err := os.Remove(artifact.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_ = os.Remove(filepath.Dir(artifact.Path))
	}
	return nil
}

func equalDigest(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	var difference byte
	for index := range left {
		difference |= left[index] ^ right[index]
	}
	return difference == 0
}
