CREATE UNIQUE INDEX volume_claims_environment_compose_key
ON volume_claims(environment_id, compose_key);
