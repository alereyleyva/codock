CREATE TABLE installations (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    owner_uid INTEGER NOT NULL CHECK (owner_uid >= 0),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    domain TEXT NOT NULL CHECK (domain = 'dev.test'),
    loopback_cidr TEXT NOT NULL CHECK (loopback_cidr GLOB '127.*/*'),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    updated_at TEXT NOT NULL CHECK (julianday(updated_at) IS NOT NULL AND julianday(updated_at) >= julianday(created_at))
) STRICT;

CREATE UNIQUE INDEX installations_singleton ON installations((1));

CREATE TABLE projects (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    installation_id TEXT NOT NULL REFERENCES installations(id),
    slug TEXT NOT NULL CHECK (
        length(slug) BETWEEN 1 AND 63
        AND slug NOT GLOB '*[^a-z0-9-]*'
        AND substr(slug, 1, 1) <> '-'
        AND substr(slug, -1, 1) <> '-'
    ),
    root_path TEXT NOT NULL CHECK (
        substr(root_path, 1, 1) = '/'
        AND instr(root_path, '//') = 0
        AND instr(root_path, '/./') = 0
        AND instr(root_path, '/../') = 0
        AND root_path NOT LIKE '%/.'
        AND root_path NOT LIKE '%/..'
        AND (root_path = '/' OR substr(root_path, -1, 1) <> '/')
    ),
    manifest_path TEXT NOT NULL CHECK (
        manifest_path = CASE WHEN root_path = '/' THEN '/codock.yaml' ELSE root_path || '/codock.yaml' END
    ),
    manifest_digest BLOB NOT NULL CHECK (length(manifest_digest) > 0),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    updated_at TEXT NOT NULL CHECK (julianday(updated_at) IS NOT NULL AND julianday(updated_at) >= julianday(created_at)),
    UNIQUE (installation_id, slug, root_path)
) STRICT;

CREATE TABLE environments (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    project_id TEXT NOT NULL REFERENCES projects(id),
    name TEXT NOT NULL CHECK (
        length(name) BETWEEN 1 AND 63
        AND name NOT GLOB '*[^a-z0-9-]*'
        AND substr(name, 1, 1) <> '-'
        AND substr(name, -1, 1) <> '-'
    ),
    installation_id TEXT NOT NULL REFERENCES installations(id),
    project_slug TEXT NOT NULL CHECK (
        length(project_slug) BETWEEN 1 AND 63
        AND project_slug NOT GLOB '*[^a-z0-9-]*'
        AND substr(project_slug, 1, 1) <> '-'
        AND substr(project_slug, -1, 1) <> '-'
    ),
    compose_project_name TEXT NOT NULL UNIQUE CHECK (
        length(compose_project_name) > 0
        AND compose_project_name NOT GLOB '*[^a-z0-9_-]*'
        AND substr(compose_project_name, 1, 1) GLOB '[a-z0-9]'
    ),
    desired_state TEXT NOT NULL CHECK (desired_state IN ('up', 'down', 'deleted')),
    desired_generation INTEGER NOT NULL CHECK (desired_generation >= 0),
    latest_requested_generation INTEGER NOT NULL CHECK (latest_requested_generation >= desired_generation),
    observed_generation INTEGER NOT NULL CHECK (observed_generation BETWEEN 0 AND desired_generation),
    status TEXT NOT NULL CHECK (status IN ('unknown', 'starting', 'ready', 'degraded', 'failed', 'stopping', 'stopped')),
    status_reason_code TEXT,
    status_message TEXT,
    last_reconciled_at TEXT CHECK (last_reconciled_at IS NULL OR julianday(last_reconciled_at) IS NOT NULL),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    updated_at TEXT NOT NULL CHECK (
        julianday(updated_at) IS NOT NULL
        AND julianday(updated_at) >= julianday(created_at)
        AND (last_reconciled_at IS NULL OR julianday(last_reconciled_at) >= julianday(created_at))
    ),
    UNIQUE (project_id, name),
    UNIQUE (installation_id, project_slug, name),
    UNIQUE (id, installation_id)
) STRICT;

CREATE TRIGGER environments_verify_project_insert
BEFORE INSERT ON environments
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM projects
        WHERE id = NEW.project_id
          AND installation_id = NEW.installation_id
          AND slug = NEW.project_slug
    ) THEN RAISE(ABORT, 'environment project identity mismatch') END;
END;

CREATE TRIGGER environments_verify_project_update
BEFORE UPDATE OF project_id, installation_id, project_slug ON environments
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM projects
        WHERE id = NEW.project_id
          AND installation_id = NEW.installation_id
          AND slug = NEW.project_slug
    ) THEN RAISE(ABORT, 'environment project identity mismatch') END;
END;

CREATE TRIGGER projects_preserve_environment_identity
BEFORE UPDATE OF installation_id, slug ON projects
WHEN EXISTS (SELECT 1 FROM environments WHERE project_id = OLD.id)
BEGIN
    SELECT RAISE(ABORT, 'project identity is retained by an environment');
END;

CREATE TABLE services (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    environment_id TEXT NOT NULL REFERENCES environments(id),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    config_digest BLOB NOT NULL CHECK (length(config_digest) > 0),
    requested INTEGER NOT NULL CHECK (requested IN (0, 1)),
    container_ids TEXT NOT NULL CHECK (json_valid(container_ids) AND json_type(container_ids) = 'array'),
    status TEXT NOT NULL CHECK (status IN ('unknown', 'starting', 'running', 'stopped', 'failed', 'missing')),
    observed_at TEXT NOT NULL CHECK (julianday(observed_at) IS NOT NULL),
    UNIQUE (environment_id, name)
) STRICT;

CREATE TABLE endpoints (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    environment_id TEXT NOT NULL REFERENCES environments(id),
    logical_name TEXT NOT NULL CHECK (
        length(logical_name) BETWEEN 1 AND 63
        AND logical_name NOT GLOB '*[^a-z0-9-]*'
        AND substr(logical_name, 1, 1) <> '-'
        AND substr(logical_name, -1, 1) <> '-'
    ),
    service_name TEXT NOT NULL CHECK (length(trim(service_name)) > 0),
    kind TEXT NOT NULL CHECK (kind IN ('http', 'tcp')),
    hostname TEXT NOT NULL UNIQUE CHECK (
        length(hostname) BETWEEN 1 AND 253
        AND hostname = lower(hostname)
        AND hostname NOT GLOB '*[^a-z0-9.-]*'
        AND hostname LIKE '%.dev.test'
    ),
    public_ip TEXT NOT NULL,
    public_port INTEGER NOT NULL CHECK (public_port BETWEEN 1 AND 65535),
    target_port INTEGER NOT NULL CHECK (target_port BETWEEN 1 AND 65535),
    scheme TEXT,
    upstream_host_ip TEXT,
    upstream_host_port INTEGER,
    status TEXT NOT NULL CHECK (status IN ('pending', 'available', 'unavailable', 'removing', 'removed')),
    reason_code TEXT,
    reason_message TEXT,
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    updated_at TEXT NOT NULL CHECK (julianday(updated_at) IS NOT NULL AND julianday(updated_at) >= julianday(created_at)),
    UNIQUE (environment_id, logical_name),
    FOREIGN KEY (environment_id, service_name) REFERENCES services(environment_id, name),
    CHECK (
        (kind = 'http' AND public_ip = '127.0.0.1' AND public_port = 80 AND scheme = 'http')
        OR
        (kind = 'tcp' AND public_ip GLOB '127.*' AND (scheme IS NULL OR (length(scheme) > 0 AND scheme NOT GLOB '*[^a-z0-9+.-]*' AND substr(scheme, 1, 1) GLOB '[a-z]')))
    ),
    CHECK (
        (upstream_host_ip IS NULL AND upstream_host_port IS NULL)
        OR
        (upstream_host_ip IS NOT NULL AND upstream_host_port IS NOT NULL AND upstream_host_ip GLOB '127.*' AND upstream_host_port BETWEEN 1 AND 65535)
    )
) STRICT;

CREATE UNIQUE INDEX endpoints_active_tcp_listener
ON endpoints(public_ip, public_port)
WHERE kind = 'tcp' AND status <> 'removed';

CREATE TABLE ip_allocations (
    endpoint_id TEXT PRIMARY KEY NOT NULL REFERENCES endpoints(id),
    address TEXT NOT NULL CHECK (address GLOB '127.*'),
    allocation_version INTEGER NOT NULL CHECK (allocation_version > 0),
    allocated_at TEXT NOT NULL CHECK (julianday(allocated_at) IS NOT NULL),
    released_at TEXT CHECK (
        released_at IS NULL
        OR (julianday(released_at) IS NOT NULL AND julianday(released_at) >= julianday(allocated_at))
    )
) STRICT;

CREATE UNIQUE INDEX ip_allocations_active_address
ON ip_allocations(address)
WHERE released_at IS NULL;

CREATE TRIGGER ip_allocations_verify_endpoint_insert
BEFORE INSERT ON ip_allocations
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM endpoints
        WHERE id = NEW.endpoint_id
          AND kind = 'tcp'
          AND public_ip = NEW.address
    ) THEN RAISE(ABORT, 'allocation must match TCP endpoint public address') END;
END;

CREATE TRIGGER ip_allocations_verify_endpoint_update
BEFORE UPDATE OF endpoint_id, address ON ip_allocations
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM endpoints
        WHERE id = NEW.endpoint_id
          AND kind = 'tcp'
          AND public_ip = NEW.address
    ) THEN RAISE(ABORT, 'allocation must match TCP endpoint public address') END;
END;

CREATE TRIGGER endpoints_preserve_allocation_address
BEFORE UPDATE OF kind, public_ip ON endpoints
WHEN EXISTS (
    SELECT 1 FROM ip_allocations
    WHERE endpoint_id = OLD.id
      AND address <> NEW.public_ip
)
BEGIN
    SELECT RAISE(ABORT, 'endpoint public address is retained by allocation');
END;

CREATE TABLE operations (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    request_id TEXT NOT NULL UNIQUE CHECK (length(trim(request_id)) > 0),
    environment_id TEXT REFERENCES environments(id),
    action TEXT NOT NULL CHECK (action IN ('setup', 'up', 'down', 'down_volumes', 'forget', 'uninstall', 'reconcile')),
    request_fingerprint BLOB NOT NULL CHECK (length(request_fingerprint) > 0),
    target_generation INTEGER,
    requested_desired_state TEXT CHECK (requested_desired_state IS NULL OR requested_desired_state IN ('up', 'down', 'deleted')),
    forget_after_down INTEGER NOT NULL CHECK (forget_after_down IN (0, 1)),
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    phase TEXT NOT NULL CHECK (length(trim(phase)) > 0),
    attempt_count INTEGER NOT NULL CHECK (attempt_count >= 0),
    last_error_code TEXT,
    last_error_message TEXT,
    next_attempt_at TEXT CHECK (next_attempt_at IS NULL OR julianday(next_attempt_at) IS NOT NULL),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    started_at TEXT CHECK (started_at IS NULL OR julianday(started_at) IS NOT NULL),
    finished_at TEXT CHECK (finished_at IS NULL OR julianday(finished_at) IS NOT NULL),
    CHECK (
        (action = 'up' AND environment_id IS NOT NULL AND target_generation IS NOT NULL AND target_generation > 0 AND requested_desired_state = 'up')
        OR (action = 'down' AND environment_id IS NOT NULL AND target_generation IS NOT NULL AND target_generation > 0 AND requested_desired_state = 'down')
        OR (action = 'down_volumes' AND environment_id IS NOT NULL AND target_generation IS NOT NULL AND target_generation > 0 AND requested_desired_state = 'deleted')
        OR (action = 'forget' AND environment_id IS NOT NULL AND target_generation IS NOT NULL AND target_generation > 0 AND requested_desired_state = 'down')
        OR (action IN ('setup', 'uninstall', 'reconcile') AND target_generation IS NULL AND requested_desired_state IS NULL)
    ),
    CHECK (action NOT IN ('setup', 'uninstall') OR environment_id IS NULL),
    CHECK (forget_after_down = CASE WHEN action = 'forget' THEN 1 ELSE 0 END),
    CHECK (
        (status = 'queued' AND started_at IS NULL AND finished_at IS NULL AND next_attempt_at IS NULL)
        OR (status = 'running' AND started_at IS NOT NULL AND finished_at IS NULL)
        OR (status IN ('succeeded', 'failed') AND started_at IS NOT NULL AND finished_at IS NOT NULL AND next_attempt_at IS NULL)
    ),
    CHECK (started_at IS NULL OR julianday(started_at) >= julianday(created_at)),
    CHECK (finished_at IS NULL OR julianday(finished_at) >= julianday(started_at))
) STRICT;

CREATE UNIQUE INDEX operations_one_running_environment
ON operations(environment_id)
WHERE environment_id IS NOT NULL AND status = 'running';

CREATE TRIGGER operations_terminal_immutable
BEFORE UPDATE ON operations
WHEN OLD.status IN ('succeeded', 'failed')
BEGIN
    SELECT RAISE(ABORT, 'terminal operation is immutable');
END;

CREATE TABLE managed_resources (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    installation_id TEXT NOT NULL REFERENCES installations(id),
    environment_id TEXT,
    kind TEXT NOT NULL CHECK (kind IN ('container', 'network', 'volume', 'generated_file', 'hosts_block', 'loopback_alias', 'http_route', 'tcp_listener', 'service_registration', 'helper_installation')),
    provider TEXT NOT NULL CHECK (provider IN ('docker', 'host', 'filesystem', 'gateway', 'daemon')),
    external_id TEXT NOT NULL CHECK (length(trim(external_id)) > 0),
    ownership_token TEXT NOT NULL CHECK (length(trim(ownership_token)) > 0),
    desired_generation INTEGER NOT NULL CHECK (desired_generation >= 0),
    metadata TEXT NOT NULL CHECK (json_valid(metadata) AND json_type(metadata) = 'object'),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    last_observed_at TEXT NOT NULL CHECK (julianday(last_observed_at) IS NOT NULL AND julianday(last_observed_at) >= julianday(created_at)),
    UNIQUE (provider, external_id),
    FOREIGN KEY (environment_id, installation_id) REFERENCES environments(id, installation_id)
) STRICT;

CREATE TABLE volume_claims (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    environment_id TEXT NOT NULL REFERENCES environments(id),
    compose_key TEXT NOT NULL CHECK (length(trim(compose_key)) > 0),
    docker_volume_id TEXT,
    class TEXT NOT NULL CHECK (class IN ('environment_owned', 'ambiguous', 'external', 'bind_mount')),
    ownership_token TEXT,
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    last_observed_at TEXT NOT NULL CHECK (julianday(last_observed_at) IS NOT NULL AND julianday(last_observed_at) >= julianday(created_at)),
    CHECK (
        (class = 'environment_owned' AND ownership_token IS NOT NULL AND length(trim(ownership_token)) > 0)
        OR (class <> 'environment_owned' AND ownership_token IS NULL)
    )
) STRICT;

CREATE TABLE generated_artifacts (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    environment_id TEXT NOT NULL REFERENCES environments(id),
    kind TEXT NOT NULL CHECK (kind = 'compose_override'),
    path TEXT NOT NULL CHECK (
        substr(path, 1, 1) = '/'
        AND instr(path, '//') = 0
        AND instr(path, '/./') = 0
        AND instr(path, '/../') = 0
        AND path NOT LIKE '%/.'
        AND path NOT LIKE '%/..'
    ),
    content_digest BLOB NOT NULL CHECK (length(content_digest) > 0),
    generation INTEGER NOT NULL CHECK (generation >= 0),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    UNIQUE (environment_id, kind, generation)
) STRICT;

CREATE TABLE host_change_receipts (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    installation_id TEXT NOT NULL REFERENCES installations(id),
    kind TEXT NOT NULL CHECK (kind IN ('hosts_block', 'loopback_alias', 'listener_service', 'helper', 'service_registration')),
    receipt_id TEXT NOT NULL CHECK (length(trim(receipt_id)) > 0),
    generation INTEGER NOT NULL CHECK (generation >= 0),
    observed_digest BLOB NOT NULL CHECK (length(observed_digest) > 0),
    updated_at TEXT NOT NULL CHECK (julianday(updated_at) IS NOT NULL)
) STRICT;

CREATE TABLE environment_tombstones (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    installation_id TEXT NOT NULL REFERENCES installations(id),
    project_slug TEXT NOT NULL CHECK (
        length(project_slug) BETWEEN 1 AND 63
        AND project_slug NOT GLOB '*[^a-z0-9-]*'
        AND substr(project_slug, 1, 1) <> '-'
        AND substr(project_slug, -1, 1) <> '-'
    ),
    environment_name TEXT NOT NULL CHECK (
        length(environment_name) BETWEEN 1 AND 63
        AND environment_name NOT GLOB '*[^a-z0-9-]*'
        AND substr(environment_name, 1, 1) <> '-'
        AND substr(environment_name, -1, 1) <> '-'
    ),
    root_path TEXT NOT NULL CHECK (
        substr(root_path, 1, 1) = '/'
        AND instr(root_path, '//') = 0
        AND instr(root_path, '/./') = 0
        AND instr(root_path, '/../') = 0
        AND root_path NOT LIKE '%/.'
        AND root_path NOT LIKE '%/..'
    ),
    compose_project_name TEXT NOT NULL CHECK (
        length(compose_project_name) > 0
        AND compose_project_name NOT GLOB '*[^a-z0-9_-]*'
        AND substr(compose_project_name, 1, 1) GLOB '[a-z0-9]'
    ),
    forget_operation_id TEXT NOT NULL REFERENCES operations(id),
    ownership_digest BLOB NOT NULL CHECK (length(ownership_digest) > 0),
    forgotten_at TEXT NOT NULL CHECK (julianday(forgotten_at) IS NOT NULL),
    retain_until TEXT NOT NULL CHECK (julianday(retain_until) IS NOT NULL AND julianday(retain_until) >= julianday(forgotten_at))
) STRICT;

CREATE TRIGGER environment_tombstones_verify_forget_insert
BEFORE INSERT ON environment_tombstones
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM operations
        WHERE id = NEW.forget_operation_id
          AND action = 'forget'
          AND status = 'succeeded'
    ) THEN RAISE(ABORT, 'tombstone requires a successful forget operation') END;
END;

CREATE TRIGGER environment_tombstones_verify_forget_update
BEFORE UPDATE OF forget_operation_id ON environment_tombstones
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM operations
        WHERE id = NEW.forget_operation_id
          AND action = 'forget'
          AND status = 'succeeded'
    ) THEN RAISE(ABORT, 'tombstone requires a successful forget operation') END;
END;

CREATE INDEX projects_installation ON projects(installation_id);
CREATE INDEX environments_project ON environments(project_id);
CREATE INDEX services_environment ON services(environment_id);
CREATE INDEX endpoints_environment ON endpoints(environment_id);
CREATE INDEX operations_environment_queue ON operations(environment_id, created_at, id);
CREATE INDEX managed_resources_installation ON managed_resources(installation_id);
CREATE INDEX managed_resources_environment ON managed_resources(environment_id);
CREATE INDEX volume_claims_environment ON volume_claims(environment_id);
CREATE INDEX generated_artifacts_environment ON generated_artifacts(environment_id);
CREATE INDEX host_change_receipts_installation ON host_change_receipts(installation_id);
CREATE INDEX environment_tombstones_identity ON environment_tombstones(installation_id, project_slug, environment_name, forgotten_at DESC);
