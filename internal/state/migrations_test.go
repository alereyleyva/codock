package state

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestDatabaseConfiguration(t *testing.T) {
	store := openTestStore(t)

	pragmas := map[string]string{
		"foreign_keys": "1",
		"journal_mode": "wal",
		"synchronous":  "2",
	}
	for pragma, want := range pragmas {
		var got string
		if err := store.db.QueryRowContext(context.Background(), "PRAGMA "+pragma).Scan(&got); err != nil {
			t.Fatalf("read %s: %v", pragma, err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %q, want %q", pragma, got, want)
		}
	}

	var busyTimeout int
	if err := store.db.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout <= 0 {
		t.Errorf("PRAGMA busy_timeout = %d, want a finite positive duration", busyTimeout)
	}
}

func TestInitialMigrationCreatesEveryEntity(t *testing.T) {
	store := openTestStore(t)
	want := []string{
		"installations",
		"projects",
		"environments",
		"services",
		"endpoints",
		"ip_allocations",
		"operations",
		"managed_resources",
		"volume_claims",
		"generated_artifacts",
		"host_change_receipts",
		"environment_tombstones",
		"environment_hostname_claims",
		"external_checkpoints",
		"installation_maintenance",
		"maintenance_queue",
		"managed_host_state",
		"uninstall_request_attachments",
	}
	for _, table := range want {
		var count int
		err := store.db.QueryRowContext(context.Background(), `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, table).Scan(&count)
		if err != nil {
			t.Fatalf("inspect table %s: %v", table, err)
		}
		if count != 1 {
			t.Errorf("table %s count = %d, want 1", table, count)
		}
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	store := openTestStore(t)
	if err := store.migrate(context.Background()); err != nil {
		t.Fatalf("second migration run: %v", err)
	}

	var count int
	if err := store.db.QueryRowContext(context.Background(), `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	available, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	if count != len(available) {
		t.Fatalf("migration count = %d, want %d", count, len(available))
	}
}

func TestFailedMigrationRollsBackSchemaAndVersion(t *testing.T) {
	store := openTestStore(t)
	available, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	invalidVersion := available[len(available)-1].version + 1
	err = store.applyMigration(context.Background(), migration{
		version: invalidVersion,
		sql:     `CREATE TABLE migration_should_rollback (id TEXT PRIMARY KEY); INSERT INTO missing_table VALUES (1);`,
	})
	if err == nil {
		t.Fatal("invalid migration succeeded")
	}

	var tableCount int
	if err := store.db.QueryRowContext(context.Background(), `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = 'migration_should_rollback'`).Scan(&tableCount); err != nil {
		t.Fatalf("inspect rolled back table: %v", err)
	}
	if tableCount != 0 {
		t.Fatalf("rolled back table count = %d, want 0", tableCount)
	}
	var versionCount int
	if err := store.db.QueryRowContext(context.Background(), `SELECT count(*) FROM schema_migrations WHERE version = ?`, invalidVersion).Scan(&versionCount); err != nil {
		t.Fatalf("inspect rolled back version: %v", err)
	}
	if versionCount != 0 {
		t.Fatalf("rolled back version count = %d, want 0", versionCount)
	}
}

func TestDocumentedUniqueConstraints(t *testing.T) {
	tests := []struct {
		name string
		exec func(*Store) error
	}{
		{"installation primary key", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO installations SELECT * FROM installations WHERE id = 'installation-1'`)
			return err
		}},
		{"single installation", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO installations (id, owner_uid, schema_version, domain, loopback_cidr, created_at, updated_at) SELECT 'installation-2', owner_uid, schema_version, domain, loopback_cidr, created_at, updated_at FROM installations WHERE id = 'installation-1'`)
			return err
		}},
		{"project identity", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO projects (id, installation_id, slug, root_path, manifest_path, manifest_digest, created_at, updated_at) SELECT 'project-2', installation_id, slug, root_path, manifest_path, manifest_digest, created_at, updated_at FROM projects WHERE id = 'project-1'`)
			return err
		}},
		{"environment project name", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO environments (id, project_id, name, installation_id, project_slug, compose_project_name, desired_state, desired_generation, latest_requested_generation, observed_generation, status, created_at, updated_at) SELECT 'environment-3', project_id, name, installation_id, project_slug, 'project_other', desired_state, desired_generation, latest_requested_generation, observed_generation, status, created_at, updated_at FROM environments WHERE id = 'environment-1'`)
			return err
		}},
		{"environment retained identity", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE environments SET project_id = 'project-1', project_slug = 'project', name = 'main', compose_project_name = 'other_name' WHERE id = 'environment-2'`)
			return err
		}},
		{"compose project name", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE environments SET compose_project_name = 'project' WHERE id = 'environment-2'`)
			return err
		}},
		{"service name", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO services SELECT 'service-2', environment_id, name, config_digest, requested, container_ids, status, observed_at FROM services WHERE id = 'service-1'`)
			return err
		}},
		{"endpoint logical name", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE endpoints SET environment_id = 'environment-1', logical_name = 'db', service_name = 'db', hostname = 'other.dev.test' WHERE id = 'endpoint-2'`)
			return err
		}},
		{"endpoint hostname", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE endpoints SET hostname = 'project.dev.test' WHERE id = 'endpoint-2'`)
			return err
		}},
		{"active tcp listener", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE endpoints SET public_ip = '127.80.0.2', public_port = 5432 WHERE id = 'endpoint-2'`)
			return err
		}},
		{"active allocation address", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO ip_allocations (endpoint_id, address, allocation_version, allocated_at) VALUES ('endpoint-2', '127.80.0.2', 1, '2026-08-12T12:00:00Z')`)
			return err
		}},
		{"operation request", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE operations SET request_id = 'request-forget' WHERE id = 'operation-running'`)
			return err
		}},
		{"one running operation", func(s *Store) error {
			_, err := s.db.Exec(`UPDATE operations SET status = 'running', started_at = created_at WHERE id = 'operation-queued'`)
			return err
		}},
		{"managed external resource", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO managed_resources (id, installation_id, environment_id, kind, provider, external_id, ownership_token, desired_generation, metadata, created_at, last_observed_at) SELECT 'resource-2', installation_id, environment_id, kind, provider, external_id, ownership_token, desired_generation, metadata, created_at, last_observed_at FROM managed_resources WHERE id = 'resource-1'`)
			return err
		}},
		{"generated artifact generation", func(s *Store) error {
			_, err := s.db.Exec(`INSERT INTO generated_artifacts (id, environment_id, kind, path, content_digest, generation, created_at) SELECT 'artifact-2', environment_id, kind, '/state/other.yaml', content_digest, generation, created_at FROM generated_artifacts WHERE id = 'artifact-1'`)
			return err
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openSeededStore(t)
			if err := test.exec(store); err == nil {
				t.Fatal("constraint accepted invalid duplicate")
			}
		})
	}
}

func TestReleasedAddressesAndRemovedListenersLeaveActiveUniqueness(t *testing.T) {
	store := openSeededStore(t)
	if _, err := store.db.Exec(`UPDATE endpoints SET status = 'removed' WHERE id = 'endpoint-1'`); err != nil {
		t.Fatalf("remove endpoint: %v", err)
	}
	if _, err := store.db.Exec(`UPDATE ip_allocations SET released_at = '2026-08-12T13:00:00Z' WHERE endpoint_id = 'endpoint-1'`); err != nil {
		t.Fatalf("release allocation: %v", err)
	}
	if _, err := store.db.Exec(`UPDATE endpoints SET public_ip = '127.80.0.2', public_port = 5432 WHERE id = 'endpoint-2'`); err != nil {
		t.Fatalf("reuse inactive listener: %v", err)
	}
	if _, err := store.db.Exec(`INSERT INTO ip_allocations (endpoint_id, address, allocation_version, allocated_at) VALUES ('endpoint-2', '127.80.0.2', 1, '2026-08-12T14:00:00Z')`); err != nil {
		t.Fatalf("reuse released allocation: %v", err)
	}
}

func TestAllocationMatchesTCPPublicAddress(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"HTTP endpoint", `INSERT INTO ip_allocations (endpoint_id, address, allocation_version, allocated_at) VALUES ('endpoint-http', '127.80.0.4', 1, '2026-08-12T12:00:00Z')`},
		{"different public address", `UPDATE ip_allocations SET address = '127.80.0.4' WHERE endpoint_id = 'endpoint-1'`},
		{"endpoint changed after allocation", `UPDATE endpoints SET public_ip = '127.80.0.4' WHERE id = 'endpoint-1'`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openSeededStore(t)
			if _, err := store.db.Exec(test.query); err == nil {
				t.Fatal("allocation and endpoint mismatch was accepted")
			}
		})
	}
}

func TestTerminalOperationsAreImmutable(t *testing.T) {
	store := openSeededStore(t)
	if _, err := store.db.Exec(`UPDATE operations SET phase = 'changed' WHERE id = 'operation-forget'`); err == nil {
		t.Fatal("terminal operation update was accepted")
	}
}

func TestEveryDocumentedForeignKey(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"project installation", `UPDATE projects SET installation_id = 'missing' WHERE id = 'project-1'`},
		{"environment project", `UPDATE environments SET project_id = 'missing' WHERE id = 'environment-1'`},
		{"environment installation", `UPDATE environments SET installation_id = 'missing' WHERE id = 'environment-1'`},
		{"environment denormalized identity", `UPDATE environments SET project_slug = 'wrong' WHERE id = 'environment-1'`},
		{"service environment", `UPDATE services SET environment_id = 'missing' WHERE id = 'service-1'`},
		{"endpoint environment", `UPDATE endpoints SET environment_id = 'missing' WHERE id = 'endpoint-1'`},
		{"endpoint service", `UPDATE endpoints SET service_name = 'missing' WHERE id = 'endpoint-1'`},
		{"allocation endpoint", `UPDATE ip_allocations SET endpoint_id = 'missing' WHERE endpoint_id = 'endpoint-1'`},
		{"operation environment", `UPDATE operations SET environment_id = 'missing' WHERE id = 'operation-running'`},
		{"managed resource installation", `UPDATE managed_resources SET installation_id = 'missing' WHERE id = 'resource-1'`},
		{"managed resource environment", `UPDATE managed_resources SET environment_id = 'missing' WHERE id = 'resource-1'`},
		{"volume environment", `UPDATE volume_claims SET environment_id = 'missing' WHERE id = 'volume-1'`},
		{"artifact environment", `UPDATE generated_artifacts SET environment_id = 'missing' WHERE id = 'artifact-1'`},
		{"receipt installation", `UPDATE host_change_receipts SET installation_id = 'missing' WHERE id = 'receipt-1'`},
		{"tombstone installation", `UPDATE environment_tombstones SET installation_id = 'missing' WHERE id = 'tombstone-1'`},
		{"tombstone forget operation", `UPDATE environment_tombstones SET forget_operation_id = 'missing' WHERE id = 'tombstone-1'`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openSeededStore(t)
			if _, err := store.db.Exec(test.query); err == nil {
				t.Fatal("foreign key accepted missing reference")
			}
		})
	}
}

func TestSchemaCheckConstraints(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"installation owner uid", `UPDATE installations SET owner_uid = -1`},
		{"installation schema version", `UPDATE installations SET schema_version = 0`},
		{"installation domain", `UPDATE installations SET domain = 'example.test'`},
		{"installation loopback cidr", `UPDATE installations SET loopback_cidr = '10.0.0.0/8'`},
		{"installation timestamp order", `UPDATE installations SET updated_at = '2026-08-11T00:00:00Z'`},
		{"project slug", `UPDATE projects SET slug = '-bad' WHERE id = 'project-1'`},
		{"project absolute root", `UPDATE projects SET root_path = 'relative', manifest_path = 'relative/codock.yaml' WHERE id = 'project-1'`},
		{"project manifest location", `UPDATE projects SET manifest_path = '/tmp/other.yaml' WHERE id = 'project-1'`},
		{"project digest", `UPDATE projects SET manifest_digest = X'' WHERE id = 'project-1'`},
		{"environment name", `UPDATE environments SET name = 'Bad' WHERE id = 'environment-1'`},
		{"environment compose name", `UPDATE environments SET compose_project_name = '-bad' WHERE id = 'environment-1'`},
		{"environment desired state", `UPDATE environments SET desired_state = 'invalid' WHERE id = 'environment-1'`},
		{"environment status", `UPDATE environments SET status = 'invalid' WHERE id = 'environment-1'`},
		{"environment generation nonnegative", `UPDATE environments SET observed_generation = -1 WHERE id = 'environment-1'`},
		{"environment observed generation", `UPDATE environments SET observed_generation = 2 WHERE id = 'environment-1'`},
		{"environment requested generation", `UPDATE environments SET desired_generation = 2 WHERE id = 'environment-1'`},
		{"service name", `UPDATE services SET name = '' WHERE id = 'service-1'`},
		{"service digest", `UPDATE services SET config_digest = X'' WHERE id = 'service-1'`},
		{"service requested boolean", `UPDATE services SET requested = 2 WHERE id = 'service-1'`},
		{"service containers json", `UPDATE services SET container_ids = '{}' WHERE id = 'service-1'`},
		{"service status", `UPDATE services SET status = 'invalid' WHERE id = 'service-1'`},
		{"endpoint kind", `UPDATE endpoints SET kind = 'udp' WHERE id = 'endpoint-1'`},
		{"endpoint target port", `UPDATE endpoints SET target_port = 0 WHERE id = 'endpoint-1'`},
		{"http binding", `UPDATE endpoints SET public_port = 8080 WHERE id = 'endpoint-http'`},
		{"tcp loopback", `UPDATE endpoints SET public_ip = '10.0.0.1' WHERE id = 'endpoint-1'`},
		{"endpoint upstream pair", `UPDATE endpoints SET upstream_host_port = 49152 WHERE id = 'endpoint-1'`},
		{"endpoint upstream loopback", `UPDATE endpoints SET upstream_host_ip = '10.0.0.1', upstream_host_port = 49152 WHERE id = 'endpoint-1'`},
		{"endpoint status", `UPDATE endpoints SET status = 'invalid' WHERE id = 'endpoint-1'`},
		{"allocation loopback", `UPDATE ip_allocations SET address = '10.0.0.1' WHERE endpoint_id = 'endpoint-1'`},
		{"allocation version", `UPDATE ip_allocations SET allocation_version = 0 WHERE endpoint_id = 'endpoint-1'`},
		{"allocation release order", `UPDATE ip_allocations SET released_at = '2026-08-11T00:00:00Z' WHERE endpoint_id = 'endpoint-1'`},
		{"operation action", `UPDATE operations SET action = 'invalid' WHERE id = 'operation-queued'`},
		{"operation status", `UPDATE operations SET status = 'invalid' WHERE id = 'operation-queued'`},
		{"operation fingerprint", `UPDATE operations SET request_fingerprint = X'' WHERE id = 'operation-queued'`},
		{"operation attempt count", `UPDATE operations SET attempt_count = -1 WHERE id = 'operation-queued'`},
		{"operation mutation scope", `UPDATE operations SET target_generation = NULL WHERE id = 'operation-queued'`},
		{"operation requested state", `UPDATE operations SET requested_desired_state = 'up' WHERE id = 'operation-queued'`},
		{"operation forget flag", `UPDATE operations SET forget_after_down = 1 WHERE id = 'operation-queued'`},
		{"operation queued lifecycle", `UPDATE operations SET started_at = created_at WHERE id = 'operation-queued'`},
		{"managed resource kind", `UPDATE managed_resources SET kind = 'invalid' WHERE id = 'resource-1'`},
		{"managed resource provider", `UPDATE managed_resources SET provider = 'invalid' WHERE id = 'resource-1'`},
		{"managed resource ownership", `UPDATE managed_resources SET ownership_token = '' WHERE id = 'resource-1'`},
		{"managed resource generation", `UPDATE managed_resources SET desired_generation = -1 WHERE id = 'resource-1'`},
		{"managed resource metadata", `UPDATE managed_resources SET metadata = '[]' WHERE id = 'resource-1'`},
		{"volume class", `UPDATE volume_claims SET class = 'invalid' WHERE id = 'volume-1'`},
		{"owned volume token", `UPDATE volume_claims SET ownership_token = NULL WHERE id = 'volume-1'`},
		{"external volume token", `UPDATE volume_claims SET class = 'external' WHERE id = 'volume-1'`},
		{"artifact kind", `UPDATE generated_artifacts SET kind = 'invalid' WHERE id = 'artifact-1'`},
		{"artifact absolute path", `UPDATE generated_artifacts SET path = 'relative' WHERE id = 'artifact-1'`},
		{"artifact digest", `UPDATE generated_artifacts SET content_digest = X'' WHERE id = 'artifact-1'`},
		{"artifact generation", `UPDATE generated_artifacts SET generation = -1 WHERE id = 'artifact-1'`},
		{"receipt kind", `UPDATE host_change_receipts SET kind = 'invalid' WHERE id = 'receipt-1'`},
		{"receipt generation", `UPDATE host_change_receipts SET generation = -1 WHERE id = 'receipt-1'`},
		{"receipt digest", `UPDATE host_change_receipts SET observed_digest = X'' WHERE id = 'receipt-1'`},
		{"tombstone slug", `UPDATE environment_tombstones SET project_slug = '-bad' WHERE id = 'tombstone-1'`},
		{"tombstone root", `UPDATE environment_tombstones SET root_path = 'relative' WHERE id = 'tombstone-1'`},
		{"tombstone compose name", `UPDATE environment_tombstones SET compose_project_name = '-bad' WHERE id = 'tombstone-1'`},
		{"tombstone digest", `UPDATE environment_tombstones SET ownership_digest = X'' WHERE id = 'tombstone-1'`},
		{"tombstone retention", `UPDATE environment_tombstones SET retain_until = '2026-08-11T00:00:00Z' WHERE id = 'tombstone-1'`},
		{"tombstone successful forget", `UPDATE environment_tombstones SET forget_operation_id = 'operation-queued' WHERE id = 'tombstone-1'`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openSeededStore(t)
			if _, err := store.db.Exec(test.query); err == nil {
				t.Fatal("check constraint accepted invalid value")
			}
		})
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store
}

func openSeededStore(t *testing.T) *Store {
	t.Helper()
	store := openTestStore(t)
	if err := seedEveryEntity(context.Background(), store); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	return store
}

func countRows(ctx context.Context, store *Store, table string) (int, error) {
	var count int
	err := store.queryRow(ctx, fmt.Sprintf("SELECT count(*) FROM %s", table)).Scan(&count)
	return count, err
}
