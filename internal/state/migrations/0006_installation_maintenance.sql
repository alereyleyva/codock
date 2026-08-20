CREATE TABLE installation_maintenance (
    installation_id TEXT PRIMARY KEY NOT NULL REFERENCES installations(id),
    environment_intake_open INTEGER NOT NULL CHECK (environment_intake_open IN (0, 1)),
    setup_intake_open INTEGER NOT NULL CHECK (setup_intake_open IN (0, 1)),
    uninstall_operation_id TEXT UNIQUE REFERENCES operations(id),
    lock_operation_id TEXT UNIQUE REFERENCES operations(id),
    CHECK (uninstall_operation_id IS NULL OR (environment_intake_open = 0 AND setup_intake_open = 0))
) STRICT;

INSERT INTO installation_maintenance (installation_id, environment_intake_open, setup_intake_open)
SELECT id, 1, 1 FROM installations;

CREATE TRIGGER installations_initialize_maintenance
AFTER INSERT ON installations
BEGIN
    INSERT INTO installation_maintenance (installation_id, environment_intake_open, setup_intake_open)
    VALUES (NEW.id, 1, 1);
END;

CREATE TABLE maintenance_queue (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    installation_id TEXT NOT NULL REFERENCES installations(id),
    operation_id TEXT NOT NULL UNIQUE REFERENCES operations(id)
) STRICT;

CREATE TRIGGER maintenance_queue_verify_operation
BEFORE INSERT ON maintenance_queue
BEGIN
    SELECT CASE WHEN NOT EXISTS (
        SELECT 1 FROM operations
        WHERE id = NEW.operation_id
          AND environment_id IS NULL
          AND action IN ('setup', 'uninstall')
    ) THEN RAISE(ABORT, 'maintenance queue requires an installation-wide operation') END;
END;

CREATE UNIQUE INDEX operations_one_running_maintenance
ON operations((1))
WHERE environment_id IS NULL AND action IN ('setup', 'uninstall') AND status = 'running';
