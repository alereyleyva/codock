CREATE TABLE managed_host_state (
    installation_id TEXT PRIMARY KEY NOT NULL REFERENCES installations(id),
    generation INTEGER NOT NULL CHECK (generation >= 0),
    hosts_receipt_id TEXT,
    hosts_generation INTEGER,
    hosts_content_digest TEXT,
    loopback_receipt_id TEXT,
    loopback_generation INTEGER,
    loopback_content_digest TEXT,
    updated_at TEXT NOT NULL CHECK (julianday(updated_at) IS NOT NULL),
    CHECK (
        (hosts_receipt_id IS NULL AND hosts_generation IS NULL AND hosts_content_digest IS NULL)
        OR
        (length(trim(hosts_receipt_id)) > 0 AND hosts_generation BETWEEN 0 AND generation AND length(trim(hosts_content_digest)) > 0)
    ),
    CHECK (
        (loopback_receipt_id IS NULL AND loopback_generation IS NULL AND loopback_content_digest IS NULL)
        OR
        (length(trim(loopback_receipt_id)) > 0 AND loopback_generation BETWEEN 0 AND generation AND length(trim(loopback_content_digest)) > 0)
    )
) STRICT;
