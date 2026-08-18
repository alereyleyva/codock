CREATE TABLE environment_hostname_claims (
    hostname TEXT PRIMARY KEY NOT NULL CHECK (
        length(hostname) BETWEEN 1 AND 253
        AND hostname = lower(hostname)
        AND hostname NOT GLOB '*[^a-z0-9.-]*'
        AND hostname LIKE '%.dev.test'
    ),
    environment_id TEXT NOT NULL REFERENCES environments(id),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    UNIQUE (environment_id, hostname)
) STRICT;

CREATE INDEX environment_hostname_claims_environment
ON environment_hostname_claims(environment_id);

INSERT INTO environment_hostname_claims (hostname, environment_id, created_at)
SELECT hostname, environment_id, created_at
FROM endpoints;
