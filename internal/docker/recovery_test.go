package docker

import (
	"errors"
	"testing"
)

func TestVerifyRecoveryLabelsRequiresEveryExactOwner(t *testing.T) {
	expected := EnvironmentOwnership{InstallationID: "installation", EnvironmentID: "environment", ComposeProject: "project", MaximumGeneration: 2}
	valid := map[string]string{
		LabelManaged: "true", LabelInstallation: "installation", LabelEnvironment: "environment",
		LabelComposeProject: "project", LabelGeneration: "1",
	}
	if err := VerifyRecoveryLabels(valid, expected); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{LabelManaged, LabelInstallation, LabelEnvironment, LabelComposeProject, LabelGeneration} {
		labels := make(map[string]string, len(valid))
		for name, value := range valid {
			labels[name] = value
		}
		delete(labels, key)
		if err := VerifyRecoveryLabels(labels, expected); !errors.Is(err, ErrOwnershipMismatch) {
			t.Fatalf("missing %s error = %v", key, err)
		}
	}
	valid[LabelGeneration] = "3"
	if err := VerifyRecoveryLabels(valid, expected); !errors.Is(err, ErrOwnershipMismatch) {
		t.Fatalf("future generation error = %v", err)
	}
}
