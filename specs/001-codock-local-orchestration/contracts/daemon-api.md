# Daemon API Contract

The CLI uses HTTP/1.1 with JSON over a per-user Unix domain socket.
The daemon does not expose a TCP control listener.
Requests and responses use UTF-8 JSON and reject unknown request fields.

## Handshake

```text
POST /daemon/info
```

Request:

```json
{
  "cli_version": "0.1.0",
  "protocol_min": 1,
  "protocol_max": 1
}
```

Response:

```json
{
  "daemon_version": "0.1.0",
  "protocol_min": 1,
  "protocol_max": 1,
  "selected_protocol": 1,
  "installation_id": "01J..."
}
```

No common protocol returns `409 Conflict` with `incompatible_protocol` and restart or upgrade guidance.

## Submit environment up

```text
POST /v1/environments/up
```

```json
{
  "request_id": "01J...",
  "project_root": "/Users/developer/code/payments",
  "manifest_path": "/Users/developer/code/payments/codock.yaml",
  "environment": "main"
}
```

Response `202 Accepted`:

```json
{
  "operation_id": "01J...",
  "status": "queued",
  "project": "payments",
  "environment": "main",
  "target_generation": 4
}
```

Submitting the same request ID and semantic request returns the existing operation.
Reusing the ID for different semantics returns `409 Conflict`.

## Submit environment down

```text
POST /v1/environments/down
```

```json
{
  "request_id": "01J...",
  "project_root": "/Users/developer/code/payments",
  "project": "payments",
  "environment": "main",
  "delete_volumes": false,
  "forget": false
}
```

`project_root` may be omitted only when `project` selects one unique tracked identity.
`forget: true` releases retained identity after verified down cleanup.
If the root is unavailable, source-less recovery uses exact current ownership labels for containers and networks and rejects `delete_volumes: true`.
The response has the same operation envelope as `up`.

## Submit setup

```text
POST /v1/setup
```

Accepts a `request_id` and starts installation-wide setup reconciliation.
It waits for active environment mutations, acquires the installation maintenance lock, and blocks new mutations until setup reaches a terminal state.

## Submit uninstall

```text
POST /v1/uninstall
```

Accepts a `request_id` and starts receipt-verified installation removal.
It atomically closes environment and setup intake, queues behind every previously accepted installation-wide operation, drains all accepted queues to terminal results, then uses the installation maintenance lock.
It preserves project data, cannot be followed by any queued resource-creating operation, and is resumable after interruption.
Later uninstall requests remain accepted as idempotent retries and attach to the single durable uninstall operation rather than creating another maintenance entry.

## Get operation

```text
GET /v1/operations/{operation_id}
```

```json
{
  "id": "01J...",
  "action": "up",
  "status": "succeeded",
  "phase": "complete",
  "project": "payments",
  "environment": "main",
  "compose_project_name": "payments",
  "target_generation": 4,
  "result": {
    "environment_status": "ready",
    "endpoints": []
  },
  "problem": null
}
```

Terminal statuses are `succeeded` and `failed`.
Mutations for one environment execute in accepted request order and are never superseded by a later request.

## List environments

```text
GET /v1/environments?project={slug}&environment={slug}
```

Both query parameters are optional exact-match filters.
The response matches the structured `codock ps` environment model.

## Get endpoint

```text
GET /v1/environments/{environment_id}/endpoints/{endpoint_name}
```

The response contains only stable external fields by default:

```json
{
  "name": "db",
  "service": "postgres",
  "kind": "tcp",
  "status": "available",
  "host": "db.payments.dev.test",
  "port": 5432,
  "scheme": "postgresql",
  "problem": null
}
```

Internal Docker bindings are reserved for authenticated debug endpoints and never returned by this route.

## Diagnostics

```text
POST /v1/doctor
```

The response contains an ordered list of checks with `ok`, `warning`, or `failed` status and the CLI contract's diagnostic fields.

## Reconcile

```text
POST /v1/reconcile
```

```json
{
  "request_id": "01J...",
  "environment_id": "01J..."
}
```

`environment_id` may be omitted for installation-wide reconciliation.
This route returns an operation envelope.

## Error envelope

All non-2xx responses use:

```json
{
  "error": {
    "code": "endpoint_conflict",
    "message": "The endpoint cannot bind its stable address.",
    "resource": "db.payments.dev.test:5432",
    "details": {},
    "remediation": "Run codock doctor to identify the conflicting listener."
  }
}
```

Expected status codes:

| Status | Meaning |
|---|---|
| `400` | Malformed JSON or invalid field value |
| `401` | Peer identity is not authorized |
| `404` | Resource is not tracked |
| `409` | Protocol, request ID, identity, ownership, or endpoint conflict |
| `422` | Valid request cannot satisfy project or Compose semantics |
| `500` | Internal failure with a safe public message |
| `503` | Docker, gateway, resolver, or another required capability is unavailable |

## Transport security

- The socket parent directory is owned by the current user with mode `0700`.
- The socket is no broader than mode `0600`.
- The daemon verifies peer identity where the platform exposes credentials.
- The CLI never follows a runtime directory or socket symlink owned by another user.
- Request bodies have fixed size limits and timeouts.
- Project-controlled values are passed as typed process arguments, never shell source.
- Configured and conventionally discovered Compose files and their static `include`, include environment/project-directory, `extends.file`, and interpolation environment-file graph are opened beneath the project root without following links and retained only in operation memory.
- Dynamic control paths and control paths outside the project are rejected; automatic environment-file discovery and Compose input override variables are disabled.
- The first Compose call reads the captured control graph through a private streaming namespace and returns the canonical model to memory.
- Codock maps validated runtime paths back to original project semantics, applies generated changes in memory, and streams one canonical model to lifecycle commands so they do not reopen control files.
- Credential-bearing runtime file inputs use private streaming endpoints; source and interpolated output are never logged or persisted.
