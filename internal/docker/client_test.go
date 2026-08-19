package docker

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateContextAcceptsLocalUnixSockets(t *testing.T) {
	tests := []Context{
		{Name: "default", Host: "unix:///var/run/docker.sock"},
		{Name: "orbstack", Host: "unix:///Users/alice/.orbstack/run/docker.sock"},
		{Name: "rootless", Host: "unix:///run/user/1000/docker.sock"},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			if err := ValidateContext(test); err != nil {
				t.Fatalf("ValidateContext() error = %v", err)
			}
		})
	}
}

func TestValidateContextRejectsRemoteEndpointsWithoutExposingCredentials(t *testing.T) {
	credential := "docker-context-canary"
	tests := []string{
		"ssh://alice:" + credential + "@build.example.test",
		"tcp://build.example.test:2376?token=" + credential,
		"https://alice:" + credential + "@build.example.test",
	}

	for _, host := range tests {
		err := ValidateContext(Context{Name: "remote", Host: host})
		if !errors.Is(err, ErrRemoteContext) {
			t.Fatalf("ValidateContext(%q) error = %v, want ErrRemoteContext", host, err)
		}
		if strings.Contains(err.Error(), credential) || strings.Contains(err.Error(), host) {
			t.Fatalf("ValidateContext() exposed endpoint credentials: %q", err)
		}
	}
}

func TestValidateEngineVersionRequiresMajorVersion28OrNewer(t *testing.T) {
	for _, version := range []string{"28.0.0", "28.5.1", "29.0.0-rc.1"} {
		if err := ValidateEngineVersion(version); err != nil {
			t.Errorf("ValidateEngineVersion(%q) error = %v", version, err)
		}
	}

	for _, version := range []string{"27.5.1", "", "not-a-version"} {
		err := ValidateEngineVersion(version)
		if !errors.Is(err, ErrUnsupportedEngine) {
			t.Errorf("ValidateEngineVersion(%q) error = %v, want ErrUnsupportedEngine", version, err)
		}
	}
}

func TestDiscoverLoopbackBinding(t *testing.T) {
	container := Container{Ports: []PortBinding{
		{TargetPort: 5432, Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "49173"},
		{TargetPort: 8080, Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "49174"},
	}}

	binding, err := DiscoverLoopbackBinding(container, 5432, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	if binding.HostIP != "127.0.0.1" || binding.HostPort != 49173 {
		t.Fatalf("DiscoverLoopbackBinding() = %+v", binding)
	}
}

func TestDiscoverLoopbackBindingRejectsUnsafeOrAmbiguousPublications(t *testing.T) {
	tests := []struct {
		name  string
		ports []PortBinding
	}{
		{name: "wildcard", ports: []PortBinding{{TargetPort: 5432, Protocol: "tcp", HostIP: "0.0.0.0", HostPort: "49173"}}},
		{name: "non-loopback", ports: []PortBinding{{TargetPort: 5432, Protocol: "tcp", HostIP: "192.0.2.10", HostPort: "49173"}}},
		{name: "invalid port", ports: []PortBinding{{TargetPort: 5432, Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "password=binding-canary"}}},
		{name: "missing", ports: nil},
		{name: "ambiguous", ports: []PortBinding{
			{TargetPort: 5432, Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "49173"},
			{TargetPort: 5432, Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "49174"},
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := DiscoverLoopbackBinding(Container{Ports: test.ports}, 5432, "tcp")
			if !errors.Is(err, ErrUnsafeBinding) {
				t.Fatalf("DiscoverLoopbackBinding() error = %v, want ErrUnsafeBinding", err)
			}
			if strings.Contains(err.Error(), "binding-canary") {
				t.Fatalf("DiscoverLoopbackBinding() exposed a credential: %q", err)
			}
		})
	}
}

func TestVerifyContainerOwnershipRequiresExactCodockAndComposeLabels(t *testing.T) {
	expected := ContainerOwnership{
		InstallationID: "installation-1",
		EnvironmentID:  "environment-1",
		ComposeProject: "payments",
		Generation:     7,
	}
	labels := map[string]string{
		LabelManaged:        "true",
		LabelInstallation:   expected.InstallationID,
		LabelEnvironment:    expected.EnvironmentID,
		LabelGeneration:     "7",
		LabelComposeProject: expected.ComposeProject,
	}
	if err := VerifyContainerOwnership(labels, expected); err != nil {
		t.Fatal(err)
	}

	for _, label := range []string{LabelManaged, LabelInstallation, LabelEnvironment, LabelGeneration, LabelComposeProject} {
		changed := cloneLabels(labels)
		changed[label] = "wrong"
		if err := VerifyContainerOwnership(changed, expected); !errors.Is(err, ErrOwnershipMismatch) {
			t.Errorf("VerifyContainerOwnership() with changed %s error = %v", label, err)
		}
	}
}

func TestVerifyVolumeOwnershipRequiresTokenAndComposeVolume(t *testing.T) {
	expected := VolumeOwnership{
		InstallationID: "installation-1",
		EnvironmentID:  "environment-1",
		Token:          "ownership-canary",
		ComposeProject: "payments",
		ComposeVolume:  "database",
	}
	labels := map[string]string{
		LabelInstallation:   expected.InstallationID,
		LabelEnvironment:    expected.EnvironmentID,
		LabelVolumeToken:    expected.Token,
		LabelComposeProject: expected.ComposeProject,
		LabelComposeVolume:  expected.ComposeVolume,
	}
	if err := VerifyVolumeOwnership(labels, expected); err != nil {
		t.Fatal(err)
	}

	for _, label := range []string{LabelInstallation, LabelEnvironment, LabelVolumeToken, LabelComposeProject, LabelComposeVolume} {
		changed := cloneLabels(labels)
		changed[label] = "wrong"
		err := VerifyVolumeOwnership(changed, expected)
		if !errors.Is(err, ErrOwnershipMismatch) {
			t.Errorf("VerifyVolumeOwnership() with changed %s error = %v", label, err)
		}
		if strings.Contains(err.Error(), expected.Token) {
			t.Fatalf("VerifyVolumeOwnership() exposed ownership token: %q", err)
		}
	}
}

func TestSafeOperationErrorPreservesCauseWithoutRenderingIt(t *testing.T) {
	credential := "password=engine-canary"
	cause := errors.New(credential)
	err := operationError("inspect Docker container", cause)
	if !errors.Is(err, cause) {
		t.Fatal("operationError() did not preserve its cause")
	}
	if strings.Contains(err.Error(), credential) {
		t.Fatalf("operationError() exposed its cause: %q", err)
	}
}

func cloneLabels(labels map[string]string) map[string]string {
	clone := make(map[string]string, len(labels))
	for key, value := range labels {
		clone[key] = value
	}
	return clone
}
