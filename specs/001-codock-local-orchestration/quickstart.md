# Quickstart Validation Guide

This guide validates the first Codock release end to end after implementation.
It is not an installation guide for current repository contents.

## Prerequisites

- A release target listed in the feature specification.
- Docker Engine 28 or newer with Docker Compose 2.24.4 or newer.
- A local Docker context.
- Go 1.26 for source builds.
- `curl`, `psql`, and `redis-cli`.
- Permission to run the explicit privileged steps in `codock setup` and `codock uninstall`.
- A trusted Codock package installation that includes the signed host helper; source builds require the separate administrator-reviewed helper install target.
- Port `127.0.0.1:80` and the configured `127.80.0.0/16` range available.

Run the full networking scenarios separately on supported macOS and Linux hosts.
Cross-compilation does not satisfy platform validation.

## Build and test

```bash
make build
make test
make integration
make e2e
```

Expected outcome:

- Unit and contract tests pass.
- Compose fixture tests prove that generated overrides replace managed fixed host bindings without changing fixture source files.
- A fixture with an undeclared wildcard or non-loopback publication is rejected before mutation and names the unsafe service and port.
- Static nested `include`, `extends.file`, and interpolation environment-file fixtures inside the project render through private streams; dynamic, traversing, symlinked, or out-of-project control paths fail before lifecycle work.
- Replacing a source, included file, or `.env` after in-memory capture starts either leaves the operation input unchanged or produces a retryable concurrent-edit error.
- Runtime directories contain only pipe nodes and credential-free generated overrides; killing the daemon at each Compose phase leaves no source, `.env`, interpolated model, or credential-bearing subprocess output on disk or in logs.
- Valid build contexts, bind mounts, configs, secrets, and service environment files keep their documented runtime path behavior after the canonical model handoff.
- Real Docker tests pass rather than skipping because Docker is unavailable.
- E2E tests use real HTTP, PostgreSQL, and Redis clients.

## Set up the host

```bash
./bin/codock setup
./bin/codock doctor
```

Expected outcome:

- Setup explains every privileged host change before requesting authorization and verifies the already packaged helper trust record.
- First enrollment displays and records the installation ID, local UID, and configured loopback CIDR; another local user cannot claim or alter that enrollment.
- Repeating `codock setup` reports no duplicate change.
- `doctor` reports supported OS, architecture, Docker, Compose, daemon, host helper, resolver, loopback range, HTTP port, gateway, and TCP forwarding as ready.
- Private daemon state and sockets are inaccessible to another unprivileged local account.

The helper contract is documented in [contracts/host-helper-api.md](contracts/host-helper-api.md).

## Prepare two conflicting projects

Create two fixture copies outside the source fixture directory:

```text
/tmp/codock-project-a
/tmp/codock-project-b
```

Each fixture must define these internal and fixed host ports in its source Compose file:

| Service | Port |
|---|---:|
| frontend | 3000 |
| api | 8080 |
| postgres | 5432 |
| redis | 6379 |

Each fixture needs a v1 manifest matching [contracts/codock.schema.json](contracts/codock.schema.json).
Use distinct project slugs, `project-a` and `project-b`, and declare `web`, `api`, `db`, and `redis` endpoints.
Record checksums of every source Compose file and manifest before startup.
Add invalid manifest fixtures with an absolute Compose path, parent traversal, and a symlink escaping the project root; each must fail before Compose or Docker is invoked.

## Run both projects

```bash
cd /tmp/codock-project-a
codock up

cd /tmp/codock-project-b
codock up
```

Expected endpoints:

```text
http://project-a.dev.test
http://api.project-a.dev.test
db.project-a.dev.test:5432
redis.project-a.dev.test:6379

http://project-b.dev.test
http://api.project-b.dev.test
db.project-b.dev.test:5432
redis.project-b.dev.test:6379
```

Expected outcome:

- Both commands report `ready`.
- No command asks for a host port or daily elevation.
- Source checksums remain unchanged.
- Normal output contains no Docker-assigned host port.
- `docker ps`, `docker inspect`, and `docker logs` show ordinary, labeled Docker resources with distinct Compose project names.

## Prove HTTP routing and streaming

```bash
curl --fail http://project-a.dev.test
curl --fail http://project-b.dev.test
curl --fail http://api.project-a.dev.test
curl --fail http://api.project-b.dev.test
```

Each response must include the fixture's distinct project identity.

Run the fixture's streaming, server-sent event, WebSocket, request-streaming, and large-upload checks.
Expected outcome: requests complete through the advertised hostname without truncation, route leakage, or connection loss during an unrelated route update.

## Prove PostgreSQL isolation on one canonical port

Insert distinct values through the advertised endpoints:

```bash
psql -h db.project-a.dev.test -p 5432 -U postgres -c "insert into identity(value) values ('project-a');"
psql -h db.project-b.dev.test -p 5432 -U postgres -c "insert into identity(value) values ('project-b');"
```

Read both values back through the same endpoints.

Expected outcome:

- Both clients connect simultaneously on public port 5432.
- Project A returns only `project-a` data.
- Project B returns only `project-b` data.

## Prove Redis isolation on one canonical port

```bash
redis-cli -h redis.project-a.dev.test -p 6379 SET project project-a
redis-cli -h redis.project-b.dev.test -p 6379 SET project project-b
redis-cli -h redis.project-a.dev.test -p 6379 GET project
redis-cli -h redis.project-b.dev.test -p 6379 GET project
```

Expected outcome: the final commands return `project-a` and `project-b` respectively while both use public port 6379.

## Run two environments of one project

From separate copies or worktrees of project A:

```bash
codock up --env main
codock up --env feature-auth
```

Expected non-default endpoints include:

```text
http://feature-auth.project-a.dev.test
http://api.feature-auth.project-a.dev.test
db.feature-auth.project-a.dev.test:5432
redis.feature-auth.project-a.dev.test:6379
```

Insert different PostgreSQL and Redis data in each environment and verify isolation.
Start mutations against unrelated environments concurrently; both should progress.
Start two mutations against one environment and verify they run in request order against the latest completed generation.

## Validate command contracts

```bash
codock ps
codock ps --project project-a --env feature-auth --json
codock endpoint db --env feature-auth --format address
codock endpoint db --env feature-auth --format url
codock endpoint db --env feature-auth --format json
codock endpoint db --env feature-auth --format env
```

Expected outcome:

- Filters return only exact matches.
- Structured output is one parseable JSON value on standard output.
- Progress does not appear on structured standard output.
- Every format uses the same stable hostname and public port.
- No result includes credentials or Docker-assigned bindings.

See [contracts/cli.md](contracts/cli.md) for output and exit-code details.

## Validate recovery

Record every stable endpoint, then perform each scenario 20 times on every release target:

1. Recreate the PostgreSQL and Redis containers.
2. Restart the Codock daemon without stopping project containers.
3. Restart Docker and wait for retained services to become ready.

Expected outcome:

- Advertised hostnames, public addresses, and public ports do not change.
- Endpoints work within 30 seconds after Docker, Codock, the target service, and required host capabilities report ready.
- A verified external listener conflict produces `unavailable` or `degraded`, identifies the exact resource, and does not claim recovery succeeded.

## Validate local-only exposure

From a separate machine or network namespace on the same LAN, attempt to connect through the host's LAN address to the managed HTTP, PostgreSQL, and Redis ports.

Expected outcome: every connection fails while connections through the Codock loopback names still work.
Do not infer this result only from listener text; test it from an external peer.

## Validate safe shutdown

Write persistent data, then run:

```bash
codock down --env feature-auth
codock up --env feature-auth
```

Expected outcome:

- `main` and its endpoints remain available throughout.
- `feature-auth` data remains after its down/up cycle.

Run `codock ps --project project-a --env feature-auth --json` and record `compose_project_name` for the ordinary Compose escape-hatch check.

Then create one environment-owned volume, one bind mount, and one external volume and run:

```bash
codock down --env feature-auth --volumes
```

Expected outcome: only the ownership-verified environment volume is removed.
The bind mount, external volume, main-environment volumes, and unrelated Docker resources remain.

Repeat explicit volume deletion 20 times, including these crash windows:

- after the ownership claim commits but before Compose creates the volume;
- after Compose creates the labeled volume but before Codock records observation;
- after deletion succeeds but before Codock records the result;
- with a pre-existing same-name volume missing or mismatching the ownership token.

Expected outcome: retries converge, matching owned volumes are removed once, and ambiguous or unrelated data is never deleted.

## Validate interrupted operations

For both `up` and `down`, terminate the daemon after each external phase: generated override, Compose invocation, Docker observation, gateway route, TCP listener, hosts reconciliation, and final state write.
Restart the daemon or repeat the same request.

Expected outcome:

- The environment converges to the accepted request in FIFO order.
- No accepted mutation is silently superseded.
- No duplicate listener, route, hosts record, container, or volume claim remains.
- No service is exposed through a wildcard or LAN address during recovery.
- A destructive phase never acts without rechecking current ownership.

## Validate diagnostics

Run one scenario for each failure class:

- missing Compose service;
- unsupported manifest field or version;
- fixed global container, volume, or network name;
- host networking or external shared network;
- Docker unavailable or remote context selected;
- port 80 or canonical TCP listener conflict;
- broken resolver record;
- partial endpoint startup;
- likely but unconfirmed VPN conflict.
- hostile manifest values containing shell metacharacters, option-like names, traversal, symlink swaps, oversized fields, and control characters;
- another local account attempting daemon/helper calls and private-state reads;
- project containers checking that Codock added no Docker socket or unrelated control path;
- valid service credentials followed through up, ps, endpoint, restart, down, private state, and logs to confirm no credential is copied.

```bash
codock doctor
codock doctor --json
```

Expected outcome: each confirmed failure names the resource, impact, cause, and remediation.
Unconfirmed VPN or restricted-Docker suspicions are warnings with a verification step.

Disconnect network access after dependencies and fixture images are installed, then run setup, up, ps, endpoint, doctor, down, and recovery.
Expected outcome: core operation succeeds with no remote request or telemetry attempt.

## Validate performance and release criteria

Create 10 active environments with 100 endpoints on the reference host from SC-007.
Run 100 timed trials each for `codock ps`, `codock endpoint db`, and `codock doctor` after warm setup.
At least 95 complete in under two seconds, measured from process invocation until complete primary output.

Run the multi-project and parallel-environment scenarios 20 times per release matrix entry and record endpoint, isolation, recovery, and volume-deletion results.
The release matrix must list exact OS, architecture, Docker Engine, Docker Desktop where applicable, and Compose versions.

SC-006, SC-008, and SC-012 require the ten-participant protocol from the feature specification before release approval.
Record timing, scripted diagnostic answers, task order, and preference without replacing the participant study with an automated test.

## Validate uninstall and escape hatch

```bash
codock uninstall
codock uninstall
```

Expected outcome:

- Repeating uninstall is safe.
- Receipt-matched Codock host changes, service registrations, gateway resources, and runtime files are removed.
- Modified or ambiguous host artifacts are preserved and reported with a manual recovery action.
- Project data remains.
- Starting the main fixture with ordinary Docker Compose works from unchanged source files, does not require Codock-generated files, and reads the data previously written through Codock.
- A retained non-default environment remains runnable with ordinary `docker compose -p <compose_project_name-from-codock-ps-json>` and the original Compose files.

## Validate moved-project recovery

Start `project-a/main`, stop it, and move or delete its project directory.

```bash
codock down --project project-a --env main --forget
codock down --project project-a --env main --forget
```

Expected outcome:

- The first command removes verified active resources, preserves volumes, reports the Compose project name, and releases the tracked identity.
- The repeated command is safe and does not remove data or unrelated resources.
- A copy moved to a new root can then run as `project-a/main` without an identity conflict and can read the preserved main-environment data.
- If any owned resource is ambiguous, forgetting stops and reports the exact manual recovery action.
- `--forget --volumes` fails safely when the source graph is unavailable; source-less recovery never deletes a volume.
- A forget tombstone makes the repeated command a verified no-op without blocking identity reuse at the new root.

Queue an `up` and `down` for one environment, then request uninstall while the first mutation runs.
Also queue setup before uninstall and attempt another setup afterward.
Expected outcome: all accepted environment and setup operations reach terminal results in FIFO order, both mutation inputs close atomically, uninstall runs last, the later setup is rejected, and no queued work recreates resources after uninstall.
