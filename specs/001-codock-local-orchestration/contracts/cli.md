# CLI Contract

This contract defines the first release command surface.
Examples use `payments/main` unless a command selects another environment.

## Common behavior

- Exit code `0` means the requested command completed with its documented successful outcome.
- Exit code `1` means an operation or diagnostic completed with a failed outcome.
- Exit code `2` means command arguments, project configuration, or protocol compatibility are invalid.
- Exit code `3` means an environment operation completed in `degraded` state.
- Human output goes to standard output.
- Errors, progress outside the primary result, and diagnostics go to standard error.
- When `--json` or a JSON format is selected, standard output contains exactly one JSON value and no progress text.
- Normal output never contains Docker-assigned host ports, internal container addresses, credentials, or stack traces.
- `--env` defaults to `main` where supported.
- Project-scoped commands search from the current directory toward the filesystem root and use the nearest `codock.yaml`.

## `codock setup`

```text
codock setup [--json]
```

Checks the supported platform and Docker installation, verifies the trusted host-helper package, installs or repairs the per-user service, initializes private paths, verifies loopback and port capabilities, and reconciles shared host infrastructure.

Successful human result:

```text
Codock setup is ready.
Daily commands run as the current user.
```

JSON result shape:

```json
{
  "status": "ready",
  "checks": [
    {
      "name": "docker_engine",
      "status": "ok",
      "message": "Docker Engine 29.4.0 is supported"
    }
  ],
  "changes": []
}
```

Setup is idempotent.
Every proposed privileged change is shown before elevation.
An interrupted setup can be repeated safely.

## `codock up`

```text
codock up [--env <name>] [--json]
```

Validates the manifest and effective Compose project before any project mutation.
It submits the desired `up` generation, waits for the operation's first terminal result, and returns `ready`, `degraded`, or `failed`.

Successful human result:

```text
Environment payments/main is ready

SERVICE     TYPE    ENDPOINT
frontend    HTTP    http://payments.dev.test
api         HTTP    http://api.payments.dev.test
postgres    TCP     db.payments.dev.test:5432
redis       TCP     redis.payments.dev.test:6379
```

JSON result shape:

```json
{
  "operation_id": "01J...",
  "project": "payments",
  "environment": "main",
  "compose_project_name": "payments",
  "status": "ready",
  "endpoints": [
    {
      "name": "db",
      "service": "postgres",
      "kind": "tcp",
      "status": "available",
      "host": "db.payments.dev.test",
      "port": 5432,
      "scheme": "postgresql"
    }
  ],
  "problems": []
}
```

A degraded result lists both available and unavailable endpoints and exits `3`.
A failed result lists every known blocker and exits `1`.

## `codock down`

```text
codock down [--project <name>] [--env <name>] [--volumes] [--forget] [--json]
```

Without `--volumes`, removes the selected environment's containers and active endpoint resources while preserving all data.
With `--volumes`, it also deletes only volumes whose current ownership labels prove they were created for that environment.
Bind mounts and external volumes are never deleted.
`--project` selects a unique tracked project identity when no manifest can be discovered, such as after a project directory moves or is deleted.
`--forget` requires or performs a successful down reconciliation, then releases the retained identity and endpoint allocation while preserving data by default.
It reports the Compose project name needed to access preserved volumes and refuses ambiguous cleanup.

Human result:

```text
Environment payments/main is down.
Volumes were preserved.
```

JSON result shape:

```json
{
  "operation_id": "01J...",
  "project": "payments",
  "environment": "main",
  "compose_project_name": "payments",
  "status": "stopped",
  "volumes": {
    "requested_for_deletion": false,
    "deleted": [],
    "preserved": ["database"]
  },
  "problems": []
}
```

If removal is partial, the command identifies each remaining owned resource and the recovery action.
Forgetting an already forgotten environment is a successful no-op when its prior ownership receipt proves completion.
The retained forget tombstone does not block a new environment with the same logical identity at another root.

## `codock ps`

```text
codock ps [--project <name>] [--env <name>] [--json]
```

Lists tracked environments and their endpoint rows.
Filters are exact slug matches and can be combined.

Human result:

```text
PROJECT    ENVIRONMENT    SERVICE     STATUS       ENDPOINT
payments   main           frontend    available    http://payments.dev.test
payments   main           postgres    available    db.payments.dev.test:5432
```

JSON result shape:

```json
{
  "environments": [
    {
      "project": "payments",
      "environment": "main",
      "compose_project_name": "payments",
      "status": "ready",
      "services": [
        {
          "name": "postgres",
          "status": "running",
          "endpoints": [
            {
              "name": "db",
              "kind": "tcp",
              "status": "available",
              "host": "db.payments.dev.test",
              "port": 5432,
              "scheme": "postgresql"
            }
          ]
        }
      ]
    }
  ]
}
```

## `codock endpoint`

```text
codock endpoint <name> [--env <name>] [--format address|url|json|env]
```

The default format is `address`.

Address:

```text
db.payments.dev.test:5432
```

URL:

```text
postgresql://db.payments.dev.test:5432
```

JSON:

```json
{
  "name": "db",
  "service": "postgres",
  "kind": "tcp",
  "status": "available",
  "host": "db.payments.dev.test",
  "port": 5432,
  "scheme": "postgresql"
}
```

Environment variable format for endpoint `db`:

```text
CODOCK_DB_HOST=db.payments.dev.test
CODOCK_DB_PORT=5432
CODOCK_DB_URL=postgresql://db.payments.dev.test:5432
```

Variable names use the uppercased endpoint slug with hyphens replaced by underscores.
HTTP address format includes `host:80`; HTTP URL format is `http://<hostname>`.
A TCP endpoint without `scheme` rejects `--format url` and `env` omits the URL variable.
The error directs the user to `--format address` or to add `scheme`.

## `codock doctor`

```text
codock doctor [--json]
```

Checks the release target, architecture, Docker Engine and Compose, context locality, daemon and protocol, private permissions, host helper, loopback range, port 80, resolver state, gateway, TCP forwarding, retained environments, endpoint reachability, and detectable VPN or rootless-Docker limitations.

Check statuses are `ok`, `warning`, and `failed`.
An unconfirmed likely cause is a warning with a verification step, not a claimed root cause.

JSON result shape:

```json
{
  "status": "failed",
  "checks": [
    {
      "name": "http_port",
      "status": "failed",
      "resource": "127.0.0.1:80",
      "impact": "HTTP endpoints cannot be advertised",
      "message": "The address is already in use",
      "remediation": "Stop the conflicting listener, then run codock doctor again"
    }
  ]
}
```

The command exits `1` when any check failed and `0` for only `ok` or `warning` checks.

## `codock uninstall`

```text
codock uninstall [--json]
```

Stops Codock-owned user services and shared data-plane processes, removes only receipt-verified host changes, removes private runtime files, and preserves project data.
It reports any modified or ambiguous artifact instead of overwriting it.
Repeating an interrupted uninstall continues safely.
After uninstall intake closes other mutations, another `codock uninstall` attaches to the same durable removal operation and reports its progress or terminal result.

Human result with a residual conflict:

```text
Codock was removed with one manual action required.

/etc/hosts contains a modified Codock block.
Review the block identified by installation 01J... and remove it manually.
Project data was preserved.
```

## Actionable errors

Structured errors use this shape:

```json
{
  "error": {
    "code": "compose_service_missing",
    "message": "Endpoint \"db\" references missing Compose service \"postgres\".",
    "resource": "endpoints.db.service",
    "details": {
      "available_services": ["api", "database", "frontend"],
      "suggestion": "database"
    },
    "remediation": "Change endpoints.db.service to an available service."
  }
}
```

Human errors present the same facts without requiring the user to inspect JSON.
