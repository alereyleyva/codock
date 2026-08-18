package endpoint

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestHostname(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		project     string
		environment string
		endpoint    string
		want        string
	}{
		{name: "main web", project: "payments", environment: "main", endpoint: "web", want: "payments.dev.test"},
		{name: "main other", project: "payments", environment: "main", endpoint: "db", want: "db.payments.dev.test"},
		{name: "non-default web", project: "payments", environment: "feature-auth", endpoint: "web", want: "feature-auth.payments.dev.test"},
		{name: "non-default other", project: "payments", environment: "feature-auth", endpoint: "db", want: "db.feature-auth.payments.dev.test"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Hostname(tt.project, tt.environment, tt.endpoint)
			if err != nil {
				t.Fatalf("Hostname() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("Hostname() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHostnameRejectsUnsafeSlugs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		project     string
		environment string
		endpoint    string
	}{
		{name: "uppercase project", project: "Payments", environment: "main", endpoint: "web"},
		{name: "project edge hyphen", project: "-payments", environment: "main", endpoint: "web"},
		{name: "environment dot", project: "payments", environment: "feature.auth", endpoint: "web"},
		{name: "endpoint userinfo", project: "payments", environment: "main", endpoint: "user@db"},
		{name: "empty endpoint", project: "payments", environment: "main", endpoint: ""},
		{name: "long label", project: strings.Repeat("a", 64), environment: "main", endpoint: "web"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := Hostname(tt.project, tt.environment, tt.endpoint); err == nil {
				t.Fatal("Hostname() error = nil, want unsafe slug error")
			}
		})
	}
}

func TestCanonicalPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		kind       domain.EndpointKind
		targetPort int
		publicPort int
		want       int
	}{
		{name: "HTTP uses port 80", kind: domain.EndpointKindHTTP, targetPort: 8080, want: 80},
		{name: "TCP defaults to target", kind: domain.EndpointKindTCP, targetPort: 5432, want: 5432},
		{name: "TCP keeps configured public port", kind: domain.EndpointKindTCP, targetPort: 8080, publicPort: 9000, want: 9000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := CanonicalPort(tt.kind, tt.targetPort, tt.publicPort)
			if err != nil {
				t.Fatalf("CanonicalPort() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("CanonicalPort() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCanonicalPortRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		kind       domain.EndpointKind
		targetPort int
		publicPort int
	}{
		{name: "unknown kind", kind: domain.EndpointKind("udp"), targetPort: 53},
		{name: "invalid target", kind: domain.EndpointKindTCP, targetPort: 0},
		{name: "invalid TCP public port", kind: domain.EndpointKindTCP, targetPort: 5432, publicPort: 65536},
		{name: "noncanonical HTTP public port", kind: domain.EndpointKindHTTP, targetPort: 8080, publicPort: 8080},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := CanonicalPort(tt.kind, tt.targetPort, tt.publicPort); err == nil {
				t.Fatal("CanonicalPort() error = nil, want invalid input error")
			}
		})
	}
}

func TestStableFormatting(t *testing.T) {
	t.Parallel()

	endpoint := domain.Endpoint{
		LogicalName:      "primary-db",
		ServiceName:      "postgres",
		Kind:             domain.EndpointKindTCP,
		Hostname:         "primary-db.payments.dev.test",
		PublicIP:         netip.MustParseAddr("127.80.20.14"),
		PublicPort:       5432,
		TargetPort:       15432,
		Scheme:           "postgresql",
		UpstreamHostPort: 49152,
		Status:           domain.EndpointStatusAvailable,
	}

	tests := []struct {
		name   string
		format func(domain.Endpoint) (string, error)
		want   string
	}{
		{name: "address", format: Address, want: "primary-db.payments.dev.test:5432"},
		{name: "URL", format: URL, want: "postgresql://primary-db.payments.dev.test:5432"},
		{name: "JSON", format: JSON, want: `{"name":"primary-db","service":"postgres","kind":"tcp","status":"available","host":"primary-db.payments.dev.test","port":5432,"scheme":"postgresql"}`},
		{name: "environment", format: Env, want: "CODOCK_PRIMARY_DB_HOST=primary-db.payments.dev.test\nCODOCK_PRIMARY_DB_PORT=5432\nCODOCK_PRIMARY_DB_URL=postgresql://primary-db.payments.dev.test:5432"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.format(endpoint)
			if err != nil {
				t.Fatalf("format error = %v", err)
			}
			if got != tt.want {
				t.Errorf("format = %q, want %q", got, tt.want)
			}
			if strings.Contains(got, "127.80.20.14") || strings.Contains(got, "15432") || strings.Contains(got, "49152") {
				t.Errorf("format exposed internal binding: %q", got)
			}
		})
	}
}

func TestHTTPFormattingUsesCanonicalPort(t *testing.T) {
	t.Parallel()

	endpoint := domain.Endpoint{
		LogicalName: "web",
		ServiceName: "frontend",
		Kind:        domain.EndpointKindHTTP,
		Hostname:    "payments.dev.test",
		PublicIP:    netip.MustParseAddr("127.0.0.1"),
		PublicPort:  80,
		TargetPort:  3000,
		Scheme:      "http",
		Status:      domain.EndpointStatusAvailable,
	}

	address, err := Address(endpoint)
	if err != nil {
		t.Fatalf("Address() error = %v", err)
	}
	if address != "payments.dev.test:80" {
		t.Errorf("Address() = %q, want %q", address, "payments.dev.test:80")
	}

	url, err := URL(endpoint)
	if err != nil {
		t.Fatalf("URL() error = %v", err)
	}
	if url != "http://payments.dev.test" {
		t.Errorf("URL() = %q, want %q", url, "http://payments.dev.test")
	}
}

func TestTCPWithoutScheme(t *testing.T) {
	t.Parallel()

	endpoint := domain.Endpoint{
		LogicalName: "redis",
		ServiceName: "redis",
		Kind:        domain.EndpointKindTCP,
		Hostname:    "redis.payments.dev.test",
		PublicPort:  6379,
		TargetPort:  6379,
		Status:      domain.EndpointStatusAvailable,
	}

	if _, err := URL(endpoint); err == nil || !strings.Contains(err.Error(), "address") || !strings.Contains(err.Error(), "scheme") {
		t.Fatalf("URL() error = %v, want guidance to use address or add scheme", err)
	}

	got, err := Env(endpoint)
	if err != nil {
		t.Fatalf("Env() error = %v", err)
	}
	want := "CODOCK_REDIS_HOST=redis.payments.dev.test\nCODOCK_REDIS_PORT=6379"
	if got != want {
		t.Errorf("Env() = %q, want %q", got, want)
	}
}

func TestFormattingRejectsCredentialBearingScheme(t *testing.T) {
	t.Parallel()

	endpoint := domain.Endpoint{
		LogicalName: "db",
		ServiceName: "postgres",
		Kind:        domain.EndpointKindTCP,
		Hostname:    "db.payments.dev.test",
		PublicPort:  5432,
		TargetPort:  5432,
		Scheme:      "postgresql://alice:secret@",
		Status:      domain.EndpointStatusAvailable,
	}

	for _, format := range []struct {
		name string
		fn   func(domain.Endpoint) (string, error)
	}{
		{name: "address", fn: Address},
		{name: "URL", fn: URL},
		{name: "JSON", fn: JSON},
		{name: "environment", fn: Env},
	} {
		t.Run(format.name, func(t *testing.T) {
			t.Parallel()

			if got, err := format.fn(endpoint); err == nil {
				t.Fatalf("format = %q, error = nil, want credential rejection", got)
			}
		})
	}
}
