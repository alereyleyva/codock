package endpoint

import "testing"

func TestEnvironmentHostnames(t *testing.T) {
	for _, test := range []struct {
		name        string
		project     string
		environment string
		endpoint    string
		want        string
	}{
		{name: "main web", project: "payments", environment: "main", endpoint: "web", want: "payments.dev.test"},
		{name: "main service", project: "payments", environment: "main", endpoint: "db", want: "db.payments.dev.test"},
		{name: "feature web", project: "payments", environment: "feature-auth", endpoint: "web", want: "feature-auth.payments.dev.test"},
		{name: "feature service", project: "payments", environment: "feature-auth", endpoint: "db", want: "db.feature-auth.payments.dev.test"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := Hostname(test.project, test.environment, test.endpoint)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("hostname = %q, want %q", got, test.want)
			}
		})
	}
}
