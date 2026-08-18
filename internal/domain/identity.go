package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

const DefaultEnvironmentName = "main"

func ResolveEnvironmentName(explicit string) (string, error) {
	if explicit == "" {
		return DefaultEnvironmentName, nil
	}
	if !validSlug(explicit) {
		return "", errors.New("environment must use slug syntax")
	}
	return explicit, nil
}

func ComposeProjectName(project, environment string) (string, error) {
	if !validSlug(project) {
		return "", errors.New("project must use slug syntax")
	}
	resolved, err := ResolveEnvironmentName(environment)
	if err != nil {
		return "", err
	}
	if resolved == DefaultEnvironmentName {
		return project, nil
	}
	digest := sha256.Sum256([]byte(project + "\x00" + resolved))
	suffix := "_" + hex.EncodeToString(digest[:6])
	prefix := project + "_" + resolved
	if len(prefix)+len(suffix) > 63 {
		prefix = prefix[:63-len(suffix)]
	}
	return prefix + suffix, nil
}
