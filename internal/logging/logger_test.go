package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestLoggerWritesStructuredJSONToLocalWriter(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, &slog.HandlerOptions{Level: slog.LevelDebug})

	logger.Debug("endpoint ready", "component", "proxy", "endpoint", "db")

	entry := decodeEntry(t, output.Bytes())
	if entry["level"] != "DEBUG" {
		t.Fatalf("level = %v, want DEBUG", entry["level"])
	}
	if entry["msg"] != "endpoint ready" {
		t.Fatalf("msg = %v, want endpoint ready", entry["msg"])
	}
	if entry["component"] != "proxy" {
		t.Fatalf("component = %v, want proxy", entry["component"])
	}
	if entry["endpoint"] != "db" {
		t.Fatalf("endpoint = %v, want db", entry["endpoint"])
	}
}

func TestLoggerRejectsSensitiveFields(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, nil).With("component", "compose")

	logger.Info(
		"configuration loaded",
		"project", "shop",
		"password", "password-canary",
		"api_token", "token-canary",
		"APIKey", "api-key-canary",
		slog.Group("database",
			"host", "127.0.0.1",
			"client_secret", "secret-canary",
		),
	)

	if strings.Contains(output.String(), "canary") {
		t.Fatalf("log contains sensitive value: %s", output.String())
	}
	entry := decodeEntry(t, output.Bytes())
	if _, exists := entry["password"]; exists {
		t.Fatal("log contains rejected password field")
	}
	if _, exists := entry["api_token"]; exists {
		t.Fatal("log contains rejected token field")
	}
	database, ok := entry["database"].(map[string]any)
	if !ok {
		t.Fatalf("database = %T, want object", entry["database"])
	}
	if _, exists := database["client_secret"]; exists {
		t.Fatal("log contains rejected nested secret field")
	}
	if database["host"] != "127.0.0.1" {
		t.Fatalf("database.host = %v, want 127.0.0.1", database["host"])
	}
	if entry["component"] != "compose" || entry["project"] != "shop" {
		t.Fatalf("safe fields were not retained: %v", entry)
	}
}

func TestLoggerRejectsSensitiveWithGroup(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, nil).WithGroup("credentials").With("value", "group-canary")

	logger.Info("credentials omitted")

	if strings.Contains(output.String(), "group-canary") {
		t.Fatalf("log contains sensitive grouped value: %s", output.String())
	}
	entry := decodeEntry(t, output.Bytes())
	if _, exists := entry["credentials"]; exists {
		t.Fatal("log contains rejected sensitive group")
	}
}

func TestLoggerRedactsCredentialsFromMessagesAndErrors(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, nil)

	logger.Error(
		"connect postgres://alice:url-canary@127.0.0.1/db with password=message-canary DB_PASSWORD=environment-canary Authorization: Bearer bearer-canary",
		"error", errors.New("request failed: api_key=error-canary"),
	)

	logged := output.String()
	for _, secret := range []string{"url-canary", "message-canary", "environment-canary", "bearer-canary", "error-canary"} {
		if strings.Contains(logged, secret) {
			t.Errorf("log contains %q: %s", secret, logged)
		}
	}
	if strings.Count(logged, Redacted) < 5 {
		t.Fatalf("log = %s, want at least five redaction markers", logged)
	}
	entry := decodeEntry(t, output.Bytes())
	if !strings.Contains(entry["msg"].(string), "postgres://alice:"+Redacted+"@127.0.0.1/db") {
		t.Fatalf("msg = %q, want redacted credential URL", entry["msg"])
	}
	if !strings.Contains(entry["error"].(string), "api_key="+Redacted) {
		t.Fatalf("error = %q, want redacted error text", entry["error"])
	}
}

func decodeEntry(t *testing.T, data []byte) map[string]any {
	t.Helper()

	var entry map[string]any
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatalf("decode log entry: %v\n%s", err, data)
	}
	return entry
}
