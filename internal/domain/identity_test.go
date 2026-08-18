package domain

import (
	"regexp"
	"strings"
	"testing"
)

func TestResolveEnvironmentNameUsesExplicitNameOrMain(t *testing.T) {
	for _, test := range []struct {
		name     string
		explicit string
		want     string
	}{
		{name: "default", want: "main"},
		{name: "explicit", explicit: "feature-auth", want: "feature-auth"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ResolveEnvironmentName(test.explicit)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("environment = %q, want %q", got, test.want)
			}
		})
	}
}

func TestResolveEnvironmentNameRejectsInsteadOfNormalizingInvalidSlugs(t *testing.T) {
	for _, name := range []string{"Feature-Auth", "feature/auth", "-feature", "feature-", strings.Repeat("a", 64)} {
		if got, err := ResolveEnvironmentName(name); err == nil {
			t.Errorf("ResolveEnvironmentName(%q) = %q, want error", name, got)
		}
	}
}

func TestComposeProjectNamePreservesMainAndSeparatesExplicitEnvironments(t *testing.T) {
	main, err := ComposeProjectName("payments", "main")
	if err != nil {
		t.Fatal(err)
	}
	if main != "payments" {
		t.Fatalf("main Compose project = %q, want payments", main)
	}

	feature, err := ComposeProjectName("payments", "feature-auth")
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := ComposeProjectName("payments", "feature-auth")
	if err != nil {
		t.Fatal(err)
	}
	other, err := ComposeProjectName("payments", "feature-auth-2")
	if err != nil {
		t.Fatal(err)
	}
	if feature != repeated || feature == main || feature == other {
		t.Fatalf("Compose names feature=%q repeated=%q main=%q other=%q", feature, repeated, main, other)
	}
	if len(feature) > 63 || !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`).MatchString(feature) {
		t.Fatalf("invalid Compose project name %q", feature)
	}
}

func TestComposeProjectNameKeepsCollisionSuffixWhenTruncated(t *testing.T) {
	project := strings.Repeat("p", 63)
	left, err := ComposeProjectName(project, strings.Repeat("a", 62)+"1")
	if err != nil {
		t.Fatal(err)
	}
	right, err := ComposeProjectName(project, strings.Repeat("a", 62)+"2")
	if err != nil {
		t.Fatal(err)
	}
	if left == right || len(left) > 63 || len(right) > 63 {
		t.Fatalf("truncated Compose names left=%q right=%q", left, right)
	}
}
