CREATE TABLE external_checkpoints (
    operation_id TEXT NOT NULL REFERENCES operations(id),
    phase TEXT NOT NULL CHECK (length(trim(phase)) > 0),
    state TEXT NOT NULL CHECK (state IN ('applying', 'observed', 'applied')),
    attempt_count INTEGER NOT NULL CHECK (attempt_count > 0),
    ownership_verified INTEGER NOT NULL CHECK (ownership_verified IN (0, 1)),
    evidence_digest BLOB,
    attempted_at TEXT NOT NULL CHECK (julianday(attempted_at) IS NOT NULL),
    observed_at TEXT CHECK (observed_at IS NULL OR julianday(observed_at) IS NOT NULL),
    applied_at TEXT CHECK (applied_at IS NULL OR julianday(applied_at) IS NOT NULL),
    PRIMARY KEY (operation_id, phase)
) STRICT;
