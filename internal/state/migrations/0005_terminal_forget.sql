PRAGMA defer_foreign_keys = ON;

DROP TRIGGER environment_tombstones_verify_forget_insert;
DROP TRIGGER environment_tombstones_verify_forget_update;

CREATE TABLE operations_next (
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
        OR (action = 'forget' AND (environment_id IS NOT NULL OR status = 'succeeded') AND target_generation IS NOT NULL AND target_generation > 0 AND requested_desired_state = 'down')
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

INSERT INTO operations_next SELECT * FROM operations;
DROP TABLE operations;
ALTER TABLE operations_next RENAME TO operations;

CREATE UNIQUE INDEX operations_one_running_environment
ON operations(environment_id)
WHERE environment_id IS NOT NULL AND status = 'running';

CREATE INDEX operations_environment_queue ON operations(environment_id, created_at, id);

CREATE TRIGGER operations_terminal_immutable
BEFORE UPDATE ON operations
WHEN OLD.status IN ('succeeded', 'failed')
BEGIN
    SELECT RAISE(ABORT, 'terminal operation is immutable');
END;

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
