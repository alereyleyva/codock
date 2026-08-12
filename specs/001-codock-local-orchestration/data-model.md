# Data Model: Codock Local Orchestration

SQLite is the durable source of Codock's desired state, allocations, operation progress, and ownership evidence.
Observed Docker and host state is refreshed through reconciliation rather than treated as permanently true.
Internal IDs are opaque random identifiers; user-facing slugs remain separate.

## Enumerations

### Environment desired state

- `up`: Compose services and declared endpoints should exist.
- `down`: active services and endpoints should be removed while owned volumes remain.
- `deleted`: active services and endpoints should be removed and selected, verified environment-owned volumes should be deleted.

### Environment status

- `unknown`: no complete observation exists.
- `starting`: the latest desired `up` generation is being applied and no final outcome is known.
- `ready`: requested services are running and every requested endpoint is usable.
- `degraded`: at least one endpoint is usable, but a requested service is not running or another endpoint is unusable.
- `failed`: no requested endpoint is usable.
- `stopping`: the latest desired `down` or `deleted` generation is being applied.
- `stopped`: the selected environment has no active services or endpoints.

### Endpoint kind

- `http`
- `tcp`

### Endpoint status

- `pending`: desired but not yet usable.
- `available`: its advertised hostname and public port reach the selected service.
- `unavailable`: reconciliation confirmed a blocker or the upstream is unusable.
- `removing`: the endpoint is being withdrawn.
- `removed`: no active route, listener, or managed record remains for it.

### Service status

- `unknown`
- `starting`
- `running`
- `stopped`
- `failed`
- `missing`

### Operation action

- `setup`
- `up`
- `down`
- `down_volumes`
- `forget`
- `uninstall`
- `reconcile`

### Operation status

- `queued`
- `running`
- `succeeded`
- `failed`

### Managed resource kind

- `container`
- `network`
- `volume`
- `generated_file`
- `hosts_block`
- `loopback_alias`
- `http_route`
- `tcp_listener`
- `service_registration`
- `helper_installation`

## Entities

### Installation

One record identifies the Codock installation owned by the current user.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key; immutable |
| `owner_uid` | integer | Required; current installing user |
| `schema_version` | integer | Required; positive |
| `domain` | string | `dev.test` in v1 |
| `loopback_cidr` | string | Valid IPv4 CIDR inside `127.0.0.0/8`; defaults to `127.80.0.0/16` |
| `created_at` | timestamp | Required |
| `updated_at` | timestamp | Required |

Relationships:

- One installation owns many projects, managed resources, and host-change receipts.

### Project

A logical project discovered from one `codock.yaml`.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `installation_id` | opaque ID | Required foreign key |
| `slug` | string | 1-63 lowercase ASCII letters, digits, or hyphens; no edge hyphen |
| `root_path` | string | Absolute, canonical project root; not passed through a shell |
| `manifest_path` | string | Must be `<root_path>/codock.yaml` |
| `manifest_digest` | bytes | Digest of the last accepted manifest |
| `created_at` | timestamp | Required |
| `updated_at` | timestamp | Required |

Constraints:

- Unique `(installation_id, slug, root_path)`.
- A tracked project slug at another root is allowed only while no environment identity or hostname conflicts.

Relationships:

- One project has many environments.

### Environment

A retained or active instance of a project.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `project_id` | opaque ID | Required foreign key |
| `name` | string | Same slug grammar as project; `main` by default |
| `installation_id` | opaque ID | Denormalized required foreign key for enforceable identity uniqueness |
| `project_slug` | string | Denormalized project slug; maintained transactionally with project identity |
| `compose_project_name` | string | Deterministic valid Compose name with collision-resistant suffix when needed |
| `desired_state` | enum | Required |
| `desired_generation` | integer | Generation currently being applied or observed |
| `latest_requested_generation` | integer | Highest generation reserved by a queued or running mutation |
| `observed_generation` | integer | Never greater than desired generation |
| `status` | enum | Required |
| `status_reason_code` | string or null | Typed reason for non-ready status |
| `status_message` | string or null | Actionable, credential-free summary |
| `last_reconciled_at` | timestamp or null | Set after an observation/apply cycle |
| `created_at` | timestamp | Required |
| `updated_at` | timestamp | Required |

Constraints:

- Unique `(project_id, name)`.
- Unique `(installation_id, project_slug, name)` across all tracked environments, including stopped environments.
- A database trigger or equivalent write path verifies that denormalized installation and project slug values match the referenced project.
- `compose_project_name` is unique among retained environments.
- `main` uses the ordinary effective Compose project name when collision-free; other environments use deterministic distinct names.

Relationships:

- One environment has many service snapshots, endpoints, operations, generated artifacts, and managed Docker resources.

### Service

A snapshot of one service in the final effective Compose model for an environment generation.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `environment_id` | opaque ID | Required foreign key |
| `name` | string | Effective Compose service name |
| `config_digest` | bytes | Digest of the relevant effective model |
| `requested` | boolean | True when selected by the current `up` operation |
| `container_ids` | JSON array | Observed IDs only; empty when absent |
| `status` | enum | Required |
| `observed_at` | timestamp | Required |

Constraints:

- Unique `(environment_id, name)`.
- Explicit global `container_name`, host networking, global volume names, globally named networks, and external shared networks are rejected before service snapshots are committed for `up`.

Relationships:

- One service can back many endpoints.

### Endpoint

A stable host-facing address for one Compose service target.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key; stable while retained |
| `environment_id` | opaque ID | Required foreign key |
| `logical_name` | string | Endpoint slug grammar; unique per environment |
| `service_name` | string | Must exist in the effective Compose model |
| `kind` | enum | `http` or `tcp` |
| `hostname` | string | Deterministically derived under `dev.test` |
| `public_ip` | IPv4 address | `127.0.0.1` for HTTP; allocated loopback address for TCP |
| `public_port` | integer | 80 for HTTP; configured or target port for TCP |
| `target_port` | integer | 1-65535 |
| `scheme` | string or null | Optional for TCP; `http` for HTTP output |
| `upstream_host_ip` | IPv4 address or null | Observed Docker host binding; always loopback when set |
| `upstream_host_port` | integer or null | Observed ephemeral port; never part of normal output |
| `status` | enum | Required |
| `reason_code` | string or null | Typed unavailability reason |
| `reason_message` | string or null | Credential-free remediation |
| `created_at` | timestamp | Required |
| `updated_at` | timestamp | Required |

Constraints:

- Unique `(environment_id, logical_name)`.
- Unique `hostname` across tracked environments.
- Unique active `(public_ip, public_port)` for TCP endpoints only.
- Unique active HTTP `hostname` route on the shared listener.
- HTTP endpoints always use `127.0.0.1:80` and route by hostname.
- TCP endpoints use one persisted `public_ip` per endpoint.
- `upstream_host_ip` must be loopback.
- Credentials are never stored in `scheme`, messages, or output fields.

Hostname rules:

- `web` in `main`: `<project>.dev.test`.
- Other endpoint in `main`: `<endpoint>.<project>.dev.test`.
- `web` outside `main`: `<environment>.<project>.dev.test`.
- Other endpoint outside `main`: `<endpoint>.<environment>.<project>.dev.test`.

### IP allocation

A durable claim on one loopback address for one TCP endpoint.

| Field | Type | Rules |
|---|---|---|
| `endpoint_id` | opaque ID | Primary key and foreign key |
| `address` | IPv4 address | Inside installation CIDR and not reserved |
| `allocation_version` | integer | Identifies allocator rules |
| `allocated_at` | timestamp | Required |
| `released_at` | timestamp or null | Null while retained |

Constraints:

- Unique active `address`.
- A retained allocation is not silently moved after a conflict.
- Allocation release does not imply immediate reuse; reuse policy must avoid stale resolver and listener confusion.

### Operation

A durable mutation or reconciliation request.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `request_id` | opaque ID | Client-provided idempotency key |
| `environment_id` | opaque ID or null | Null for installation-wide setup/uninstall |
| `action` | enum | Required |
| `request_fingerprint` | bytes | Digest of normalized request semantics |
| `target_generation` | integer or null | Environment desired generation |
| `requested_desired_state` | enum or null | Required for environment mutations |
| `forget_after_down` | boolean | True only for an explicit forget request |
| `status` | enum | Required |
| `phase` | string | Current observable apply phase |
| `attempt_count` | integer | Non-negative |
| `last_error_code` | string or null | Typed and credential-free |
| `last_error_message` | string or null | Actionable and credential-free |
| `next_attempt_at` | timestamp or null | For bounded retries |
| `created_at` | timestamp | Required |
| `started_at` | timestamp or null | Set on first execution |
| `finished_at` | timestamp or null | Set on terminal status |

Constraints:

- Unique `request_id`.
- Reusing a request ID with a different fingerprint is a conflict.
- At most one operation per environment is `running`.
- Queued operations for one environment are selected by creation order and every accepted mutation reaches a terminal success or failure before the next starts.
- Installation-wide setup waits for every accepted environment queue to drain before acquiring the installation maintenance lock.
- Installation-wide operations use one durable FIFO maintenance queue.
- Accepting uninstall atomically closes environment and setup mutation intake, places uninstall after every previously accepted setup operation, drains every accepted queue to terminal results, and then acquires the installation maintenance lock; no operation can recreate resources after removal begins.
- Uninstall intake remains available only for idempotent retry requests, which attach to the one durable uninstall operation and return its current or terminal result instead of creating another queue entry.

### Managed resource

Evidence that Codock owns or manages an external resource.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `installation_id` | opaque ID | Required foreign key |
| `environment_id` | opaque ID or null | Null for shared infrastructure |
| `kind` | enum | Required |
| `provider` | string | `docker`, `host`, `filesystem`, `gateway`, or `daemon` |
| `external_id` | string | Provider identifier, not a display name alone |
| `ownership_token` | string | Must match a provider label or trusted receipt |
| `desired_generation` | integer | Generation that owns the resource |
| `metadata` | JSON object | Non-secret inspection metadata |
| `created_at` | timestamp | Required |
| `last_observed_at` | timestamp | Required |

Constraints:

- Unique `(provider, external_id)`.
- Destructive actions require durable ownership evidence and matching observed labels or receipts.
- A name prefix is never sufficient ownership proof.

### Volume claim

Classifies storage associated with an environment.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `environment_id` | opaque ID | Required foreign key |
| `compose_key` | string | Volume key from effective Compose model |
| `docker_volume_id` | string or null | Observed name or ID |
| `class` | enum | `environment_owned`, `ambiguous`, `external`, or `bind_mount` |
| `ownership_token` | string or null | Required for `environment_owned` deletion |
| `created_at` | timestamp | Required |
| `last_observed_at` | timestamp | Required |

Constraints:

- An `environment_owned` claim and random token are committed before Compose can create the volume, and generated volume labels carry that token plus installation and environment IDs.
- A pre-existing volume without the complete expected label set is classified as external or ambiguous, never environment-owned.
- `down --volumes` deletes only `environment_owned` records whose current Docker, Compose, installation, environment, and token labels all match the durable claim.
- Bind mounts and external volumes are never deleted.

### Generated artifact

A Codock-owned file such as a Compose override.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `environment_id` | opaque ID | Required foreign key |
| `kind` | string | `compose_override` in v1 |
| `path` | string | Must be inside the environment's Codock-owned state directory |
| `content_digest` | bytes | Required |
| `generation` | integer | Required |
| `created_at` | timestamp | Required |

Constraints:

- Unique `(environment_id, kind, generation)`.
- Generated paths cannot escape Codock-owned directories after canonical resolution.

### Host-change receipt

The user database stores a reference to the root-owned receipt maintained by `codock-host-helper`.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key |
| `installation_id` | opaque ID | Required foreign key |
| `kind` | string | Hosts block, alias, listener service, helper, or service registration |
| `receipt_id` | opaque ID | Identifier returned by the helper |
| `generation` | integer | Monotonically increasing helper generation |
| `observed_digest` | bytes | Last helper-reported artifact digest |
| `updated_at` | timestamp | Required |

The root-owned receipt records installation ID, authorized UID, original metadata, previous and intended hashes, managed content, and installed artifact identities.
It is not stored in the user-writable database.

### Environment tombstone

Minimal proof that a retained identity was released successfully.

| Field | Type | Rules |
|---|---|---|
| `id` | opaque ID | Primary key; differs from any reused active environment ID |
| `installation_id` | opaque ID | Required foreign key |
| `project_slug` | string | Prior project identity |
| `environment_name` | string | Prior environment identity |
| `root_path` | string | Prior canonical root for diagnostics |
| `compose_project_name` | string | Needed to access preserved data |
| `forget_operation_id` | opaque ID | Terminal successful forget operation |
| `ownership_digest` | bytes | Digest of verified removed or preserved resource evidence |
| `forgotten_at` | timestamp | Required |
| `retain_until` | timestamp | Bounded idempotency retention deadline |

Constraints:

- Tombstones do not participate in active environment, Compose name, endpoint hostname, or allocation uniqueness.
- A repeated `--forget` with no matching active environment returns the latest matching tombstone result.
- Reusing the logical identity at a new root creates a new Environment with a new internal ID and does not delete the tombstone early.

## Relationships

```text
Installation
  1 -> many Project
  1 -> many ManagedResource
  1 -> many HostChangeReceipt
  1 -> many EnvironmentTombstone

Project
  1 -> many Environment

Environment
  1 -> many Service
  1 -> many Endpoint
  1 -> many Operation
  1 -> many VolumeClaim
  1 -> many GeneratedArtifact
  1 -> many ManagedResource

Service
  1 -> many Endpoint

Endpoint
  1 -> 0..1 IPAllocation
```

## State transitions

### Environment lifecycle

```text
unknown -> starting
stopped -> starting
failed -> starting
degraded -> starting
ready -> starting

starting -> ready
starting -> degraded
starting -> failed

ready -> degraded
ready -> failed
degraded -> ready
degraded -> failed
failed -> degraded
failed -> ready

ready -> stopping
degraded -> stopping
failed -> stopping
starting -> stopping
stopped -> stopping

stopping -> stopped
stopping -> degraded
stopping -> failed
```

`stopping -> degraded` or `failed` means removal was partial and the remaining resource plus remediation is recorded.
After one operation reaches a terminal result, the next queued generation can move the environment into the state needed for that request.

### Endpoint lifecycle

```text
pending -> available
pending -> unavailable
removed -> pending
available -> unavailable
unavailable -> available
available -> removing
unavailable -> removing
pending -> removing
removing -> removed
removing -> unavailable
```

An endpoint may move from `available` to `unavailable` after drift is observed.
Recovery preserves its hostname, public address, and public port.

### Operation lifecycle

```text
queued -> running
running -> succeeded
running -> failed
```

A failed operation can be retried through a new operation or by the reconciler updating attempt metadata while the operation remains `running`.
Accepted environment mutations are never superseded; they execute in FIFO order.
Terminal operation records are immutable except for retention cleanup.

## Transaction boundaries

1. Accepting an environment mutation reserves the next generation and inserts an ordered operation in one transaction without replacing the current operation's desired state.
2. Starting that operation makes its requested state and generation current in one transaction; the next queued operation cannot start until it finishes.
3. Endpoint identity and first IP allocation are committed in one transaction before a listener or resolver record is created.
4. Volume claims and ownership tokens are committed before generated configuration can create a volume.
5. No SQLite transaction remains open while invoking Docker, Compose, Caddy, or the host helper.
6. Each externally applied phase records observed ownership and phase progress in a short follow-up transaction.
7. Destructive work records verified ownership before the external delete and records the result afterward.
8. Startup migrations complete before the daemon socket accepts requests.

## Data retention and secrets

- Environment records, stable endpoints, and allocations remain after normal `down` so a later `up` can restore the same developer-facing addresses.
- Operation history is retained for diagnostics under a bounded policy defined during implementation.
- Temporary Docker host ports are stored because reconciliation needs them, but normal CLI contracts never expose them.
- Codock does not store project environment variables, database passwords, Redis credentials, Compose secrets, or credential-bearing URLs.
- Compose source graphs, `.env` inputs, and interpolated effective models exist only in bounded process memory and credential-free pipe nodes; they are never written to SQLite, generated artifacts, diagnostics, or logs.
- Error text and structured logs pass through redaction before persistence.
