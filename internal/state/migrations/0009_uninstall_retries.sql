CREATE TABLE uninstall_request_attachments (
    request_id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(request_id)) > 0),
    operation_id TEXT NOT NULL REFERENCES operations(id),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL)
) STRICT;

INSERT INTO uninstall_request_attachments (request_id, operation_id, created_at)
SELECT request_id, id, created_at FROM operations WHERE action = 'uninstall';

CREATE TRIGGER uninstall_request_attachments_verify_operation
BEFORE INSERT ON uninstall_request_attachments
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM operations
        WHERE id = NEW.operation_id
          AND action = 'uninstall'
    ) THEN RAISE(ABORT, 'uninstall request attachment requires an uninstall operation') END;
    SELECT CASE WHEN EXISTS (
        SELECT 1 FROM operations
        WHERE request_id = NEW.request_id
          AND id <> NEW.operation_id
    ) THEN RAISE(ABORT, 'request ID belongs to another operation') END;
END;

CREATE TRIGGER operations_reject_attached_uninstall_request
BEFORE INSERT ON operations
WHEN EXISTS (
    SELECT 1 FROM uninstall_request_attachments
    WHERE request_id = NEW.request_id
      AND operation_id <> NEW.id
)
BEGIN
    SELECT RAISE(ABORT, 'request ID belongs to an uninstall operation');
END;

DROP TRIGGER operations_terminal_immutable;

CREATE TRIGGER operations_terminal_immutable
BEFORE UPDATE ON operations
WHEN OLD.status IN ('succeeded', 'failed')
 AND NOT (
    OLD.action = 'uninstall'
    AND NEW.id = OLD.id
    AND NEW.request_id = OLD.request_id
    AND NEW.environment_id IS OLD.environment_id
    AND NEW.action = OLD.action
    AND NEW.request_fingerprint = OLD.request_fingerprint
    AND NEW.target_generation IS OLD.target_generation
    AND NEW.requested_desired_state IS OLD.requested_desired_state
    AND NEW.forget_after_down = OLD.forget_after_down
    AND NEW.status = 'queued'
    AND NEW.phase = 'queued'
    AND NEW.attempt_count = OLD.attempt_count
    AND NEW.last_error_code IS NULL
    AND NEW.last_error_message IS NULL
    AND NEW.next_attempt_at IS NULL
    AND NEW.created_at = OLD.created_at
    AND NEW.started_at IS NULL
    AND NEW.finished_at IS NULL
    AND NEW.maintenance_result IS NULL
 )
BEGIN
    SELECT RAISE(ABORT, 'terminal operation is immutable');
END;
