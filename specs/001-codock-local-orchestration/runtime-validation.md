# Docker Runtime Validation

**Date**: 2026-08-12

**Host**: macOS arm64

**Docker context**: `orbstack`

**Docker client/server**: 29.4.0 / 29.4.0

**Docker Compose**: 5.1.2

This validation covers the Docker and host-network assumptions that can be exercised on the current machine.
It does not establish Docker Desktop or native Linux support.

## Release Matrix

| Operating system | Architecture | Docker distribution | Engine | Compose | Status | Evidence |
|---|---|---|---|---|---|---|
| macOS | arm64 | OrbStack | 29.4.0 | 5.1.2 | Partial | Results below; helper and full data-plane validation remain open |
| macOS | amd64 | Docker Desktop | Pending | Pending | Not run | Dedicated release host required |
| macOS | arm64 | Docker Desktop | Pending | Pending | Not run | Dedicated release host required |
| Linux | amd64 | Native and rootless | Pending | Pending | Not run | Dedicated release host required |
| Linux | arm64 | Native and rootless | Pending | Pending | Not run | Dedicated release host required |

## Results

| Validation | Result | Evidence |
|---|---|---|
| Docker daemon availability | PASS | Client reached local OrbStack Engine 29.4.0 through context `orbstack` |
| Minimum Engine and Compose versions | PASS | Engine 29.4.0 is newer than 28; Compose 5.1.2 is newer than 2.24.4 |
| `!override` port replacement | PASS | Effective `db.ports` contained one target, `host_ip: 127.0.0.1`, target 5432, and no fixed published port |
| Two conflicting Compose projects | PASS | `codock-validation-a` and `codock-validation-b` ran simultaneously from the same source definition containing `5432:5432` |
| Ephemeral loopback publication | PASS | Docker assigned A `127.0.0.1:32769` and B `127.0.0.1:32768` for container target 5432 |
| Real PostgreSQL isolation | PASS | `psql` wrote and read `project-a` through A and `project-b` through B |
| Source immutability | PASS | SHA-256 digests of source and generated override were unchanged after startup and protocol tests |
| Container recreation discovery | PASS | Recreating A changed its binding from `127.0.0.1:32769` to `127.0.0.1:32770`; Engine inspection reported the new value |
| Old binding removal | PASS | PostgreSQL on A's previous port 32769 returned connection refused after recreation |
| Data retained on recreation | PASS | PostgreSQL on the new port 32770 returned `project-a` |
| LAN isolation from this host | PASS | Connections to `192.168.1.131:32769` and `192.168.1.131:32768` were refused while loopback connections worked |
| Compose configuration over FIFO | PASS | `docker compose config` parsed a main Compose document streamed through a named pipe |
| Compose lifecycle over FIFO | PASS | `docker compose up` started PostgreSQL from a main Compose document streamed through a named pipe and assigned `127.0.0.1:32771` |
| Arbitrary macOS `127/8` bind without alias | EXPECTED FAILURE | Binds to `127.80.1.10:5432` and `127.80.1.11:5432` failed with errno 49, `Can't assign requested address` |
| Unprivileged port 80 bind | EXPECTED FAILURE | Bind to `127.0.0.1:80` failed with errno 13, `Permission denied` |
| Compose project isolation metadata | PASS | Containers carried distinct `com.docker.compose.project` labels for A, B, and pipe fixtures |
| Test resource cleanup | PASS | All three temporary Compose projects, containers, networks, and anonymous fixture volumes were removed |

## 2026-08-18 US1 Spike Run

| Task | Result | Current-host evidence |
|---|---|---|
| T027 Compose override | PASS | Compose 5.1.2 replaced fixed ports across profiles and multiple files; two OrbStack projects received distinct `127.0.0.1` ephemeral ports and source checksums stayed unchanged |
| T028 private control streams | PASS | Compose 5.1.2 consumed six FIFO-backed include, extends, interpolation, and service environment inputs plus a canonical lifecycle stream; config `content` and an environment-backed secret ran after both original runtime files were removed, with no Codock credential file; the production adapter also passed canonical `up --wait` and `down` |
| T029 Docker publication | PASS | OrbStack Engine 29.4.0 changed a PostgreSQL binding from `127.0.0.1:32789` to `127.0.0.1:32790` after recreation; protocol access moved to the new binding and non-loopback interfaces refused it |
| T030 platform loopback | BLOCKED | macOS arm64 returned `EADDRNOTAVAIL` for unaliased `127.80.1.10` and `127.80.1.11`; the required helper-backed `/32` aliases are not installed, so the positive bind path cannot run |
| T031 embedded Caddy | PASS | Exact hosts, bidirectional streaming, SSE, WebSocket, an 8 MB upload, and live route replacement passed under `-race` on an unprivileged loopback listener |
| T032 TCP forwarding | PASS | Synthetic half-close plus real PostgreSQL 16 and Redis 7 protocol traffic passed through the test proxy under `-race` |

T030 remains a host-capability gate.
Its helper-backed macOS alias path cannot pass until the required `/32` aliases are installed.

## 2026-08-18 US1 Vertical Slice

| Task | Result | Current-host evidence |
|---|---|---|
| T041 multi-project E2E | PASS WITH INJECTED HOST ADAPTER | OrbStack ran the two fixture projects concurrently with four containers and four endpoints each. Real Compose override/lifecycle, Docker labels and inspection, PostgreSQL, Redis, Caddy routing, and TCP forwarding were used. All eight endpoint responses matched the owning project. Source checksums were unchanged, standard `docker ps` and `docker inspect` found all managed containers, and operation output contained only canonical ports. The adapter replaced only helper-managed aliases and the privileged port 80 listener with unprivileged loopback listeners. |
| T042 external-peer isolation | PASS ON ORBSTACK | A real project was started through the same E2E path. HTTP, PostgreSQL, and Redis worked locally through loopback-only injected listeners. An Alpine container then targeted the host's non-loopback interface at each listener port, and every connection was refused. `host.docker.internal` was not used because OrbStack can forward that special gateway into host loopback. This is container-peer evidence, not a physical-LAN release test. |
| T060 up reconciliation | PASS | Unit tests verify that Compose, Docker, resolver, HTTP, and TCP observations all finish before preparation or mutation. The E2E then exercises canonical capture, accepted-state persistence, Compose up, post-up Docker ownership and binding inspection, resolver handoff, HTTP/TCP reconciliation, reachability, and final status. Partial reachability maps to `degraded` instead of success. |
| T061 daemon operations | PASS | State and daemon tests cover atomic generation reservation, FIFO start, semantic request-ID idempotency, conflict rejection, polling, terminal updates, and stable result mapping without upstream bindings. |
| T062 CLI up | PASS | CLI tests cover nearest-ancestor discovery handoff, human and single-value JSON output, stderr-only progress, canonical endpoint rendering, and exit codes 0, 3, and 1 for `ready`, `degraded`, and `failed`. |
| T063 fixtures | PASS | `test/fixtures/conflicting-ports/project-a` and `project-b` each define web 3000, API 8080, PostgreSQL 5432, and Redis 6379 with the same fixed host publications. |
| T064 validation run | PARTIAL | Unit, contract, build, vet, race, supported integration, E2E, E2E race, and source-checksum checks passed. The unmodified full integration suite still fails its explicit T030 capability test because the helper-managed macOS aliases are absent. |

Commands and outcomes:

```text
go test ./...                                                     PASS
go test ./test/contract                                          PASS
go test -race ./...                                               PASS
go test -tags=integration ./...                                  FAIL: T030 capability unavailable
go test -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1             PASS
go test -race -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1             PASS
go test -tags=e2e ./test/e2e                                     PASS
go test -race -tags=e2e ./test/e2e                               PASS
go vet ./...                                                      PASS
go build ./cmd/codock ./cmd/codock-host-helper                   PASS
```

The first full integration attempt timed out in the FIFO-backed canonical runtime test and left its Compose child process behind.
After removing that child, the same test passed alone in 12.46 seconds.
A later supported-integration run, excluding only the explicit T030 capability test by command, passed in 25.59 seconds and passed under the race detector in 26.12 seconds.
The full suite is still recorded as failed rather than treating the capability exclusion as a pass.

## 2026-08-18 US2 Parallel Environments

| Task | Result | Current-host evidence |
|---|---|---|
| T065-T067 identity and queue units | PASS | Tests cover explicit-over-default environment selection, strict slugs, main and non-main hostnames, deterministic length-bounded Compose names, durable generation reservation across database reopen, request-ID semantics, one running operation per environment, FIFO execution, bounded concurrency, and startup resume. |
| T068 identity conflicts | PASS | Integration tests reject retained logical identity, Compose project name, and endpoint hostname conflicts. Typed errors include both the retained root and requested root. |
| T069 daemon environment contract | PASS | Explicit `feature-auth` targeting, generation envelopes, idempotent duplicate request IDs, divergent request-ID conflicts, strict JSON, and invalid environment rejection passed. |
| T070 multi-environment E2E | PASS WITH INJECTED HOST ADAPTER | OrbStack ran `payments/main` and `payments/feature-auth` concurrently from separate fixture roots. Each environment had a distinct Compose project, three containers, one network, two named volumes, three hostnames, PostgreSQL rows, and Redis values. The adapter used unprivileged loopback listeners instead of helper-provisioned addresses and port 80. |
| T073-T075 durable workers | PASS | Accepted generations are committed with identity and hostname claims before wakeup. A running generation is selected before queued work after restart, while unrelated environment workers run concurrently under a global bound. |
| T079 repeated acceptance | PASS ON CURRENT HOST | The final Docker-backed run completed 20 of 20 trials in 517.254 seconds. Every trial started both environments concurrently and checked Compose resources plus bounded PostgreSQL and Redis endpoint convergence and data isolation. |

The first 20-trial attempt passed 18 trials and failed two during early Compose reconciliation.
Diagnostic reruns found that a FIFO writer could append the generated override twice while Compose still held one reader, producing duplicate `services` keys.
`internal/compose/stream_test.go` now reproduces that failure, and the stream writer waits for the current reader to close before serving another read.
The Compose stream and canonical lifecycle integration tests then passed three consecutive runs.

One supported-integration attempt also hit the previously observed cleanup-time `broken pipe` after Compose had removed its resources.
That attempt remains a failure.
A clean rerun passed, and the final post-fix supported integration run passed in 24.262 seconds.

Commands and outcomes:

```text
go test ./...                                                        PASS
go test -race ./...                                                  PASS
go test ./internal/domain ./internal/endpoint ./internal/state \
  ./internal/reconcile ./internal/cli ./internal/daemon \
  ./test/contract -count=20                                         PASS
go test -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1                PASS after one failed cleanup-time attempt
go test -race -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1                PASS
go test -tags=e2e ./test/e2e -count=1                                PASS
go test -race -tags=e2e ./test/e2e -count=1                          PASS
go test -tags=e2e ./test/e2e \
  -run '^TestMainAndFeatureEnvironmentIsolationAndConcurrency$' \
  -count=20                                                          PASS, 20/20, 517.254s
go vet ./...                                                         PASS
go build ./cmd/codock ./cmd/codock-host-helper                      PASS
```

This is OrbStack and injected-host evidence only.
It does not validate Docker Desktop, native or rootless Linux, helper-managed macOS aliases, privileged listener transfer, physical-LAN isolation, or release-platform parity.
T029, T030, and T064 remain open for those missing capabilities and hosts.

## 2026-08-18 US3 Stable Queries and Standard Clients

| Task | Result | Current-host evidence |
|---|---|---|
| T080-T081 CLI contracts | PASS | Golden tests cover sorted human and JSON `ps` output, exact combined filters, address, URL, JSON, env, HTTP port 80, missing schemes, safe variable names, credential rejection, and exit codes. |
| T082 daemon query contract | PASS | SQLite-backed contract tests exercise exact project and environment filters plus endpoint lookup. Responses omit public IPs, target ports, upstream bindings, container IDs, config digests, and credential canaries. |
| T083 machine output | PASS | Subprocess tests confirm JSON stdout contains one value, diagnostics stay off stdout, and errors use stderr with the documented exit code. |
| T084 standard clients | PASS WITH INJECTED HOST ADAPTER | `curl` 8.7.1, `psql` 16.15, and `redis-cli` 7.4.10 connected to HTTP, PostgreSQL, and Redis after discovering each endpoint through the CLI query path. The test uses the injected adapter's loopback listener because T030 aliases and the privileged port 80 listener are unavailable on this host. |
| T085-T087 state and daemon queries | PASS | The read model selects only environment, service, and stable endpoint columns. Exact SQL equality filters and stable endpoint routes return deterministic public objects and `404` for missing endpoints. |
| T088-T091 rendering and commands | PASS | `ps` and `endpoint` sort output, strip daemon selection IDs from CLI JSON, validate schemes before writing, omit URL variables when no scheme exists, discover the current project, select one exact environment, and keep primary output on stdout. |
| T092 validation run | PASS WITH EXISTING PLATFORM GATE | Unit, race, contract, supported integration, supported integration race, E2E, E2E race rerun, vet, and build commands passed. The unmodified integration suite still fails only at T030. |

Commands and outcomes:

```text
go test ./...                                                        PASS
go test -race ./...                                                  PASS
go test ./test/contract -count=1                                    PASS
go test -race ./test/contract -count=1                              PASS
go test -tags=integration ./... -count=1                            FAIL: T030 capability unavailable
go test -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1                PASS after one FIFO interpolation failure
go test -race -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1                PASS
go test -tags=e2e ./test/e2e -count=1                                PASS, 85.293s
go test -race -tags=e2e ./test/e2e -count=1                          PASS on rerun, 84.852s
go vet ./...                                                         PASS
go build ./cmd/codock ./cmd/codock-host-helper                      PASS
```

The first supported-integration attempt failed in the existing canonical-runtime test because Compose reported `ROOT_IMAGE` missing during interpolation.
The clean rerun passed in 27.598 seconds, and the race run passed in 26.386 seconds.

The first full E2E race attempt failed in the existing local-only test when PostgreSQL returned an unexpected EOF during startup.
The complete race suite passed on the clean rerun.

The standard-client test proves the query, rendering, and client flow against real services and native client binaries.
It does not replace the open helper-backed alias, privileged listener, Docker Desktop, Linux, or physical-LAN release evidence.

## Conclusions

The core Docker publication path is valid on macOS arm64 with OrbStack:

```text
container:5432
  -> 127.0.0.1:<Docker-assigned-port>
  -> native Codock data plane
```

Compose 5.1.2 reliably replaces the fixed source publication through `!override` and permits independent projects to use the same target port.
Engine inspection detects the new host port after recreation, and real PostgreSQL data stays isolated.

The host tests also confirm two privileged-operation assumptions:

- macOS requires explicit aliases before binding the proposed `127.80.0.0/16` endpoint addresses;
- an unprivileged process cannot bind port 80 on this host.

The host helper and descriptor-passing design remain required.

Compose accepts the full control graph and canonical lifecycle model through named pipes.
Runtime configs work as canonical config `content`, and runtime secrets work as environment-backed Compose secrets.
OrbStack does not support config or secret FIFOs because it bind-mounts those sources instead of snapshotting them.

## Remaining Gates

- Repeat the same runtime scenarios with Docker Desktop on current and previous supported macOS releases.
- Run on every supported native Linux family and rootless Docker configuration.
- Validate privileged macOS `/32` alias creation, reconciliation, and removal through the signed helper.
- Validate low-port listener descriptor passing for HTTP port 80 and TCP ports below 1024.
- Repeat the private control graph, config-content, and environment-backed-secret test on every supported Compose release target.
- Validate the implemented TCP proxy through helper-provisioned stable `127.80.x.y` addresses instead of injected listeners.
- Repeat PostgreSQL and Redis same-port isolation through those helper-provisioned addresses.
- Validate the implemented Caddy gateway through the helper-provided `127.0.0.1:80` listener rather than an unprivileged injected port.
- Validate LAN isolation from a separate physical or network-namespace peer; same-host LAN-address refusal is useful but not sufficient release evidence.
- Run the repeated recovery counts and full release matrix from `quickstart.md`.

## Commands Used

The temporary source Compose file declared PostgreSQL with `5432:5432`.
The generated override used:

```yaml
services:
  db:
    ports: !override
      - target: 5432
        host_ip: 127.0.0.1
        protocol: tcp
```

Representative validation commands:

```bash
docker compose -p codock-validation-a \
  -f compose.yaml \
  -f codock.override.yaml \
  up -d --wait

docker inspect codock-validation-a-db-1 \
  --format '{{json .NetworkSettings.Ports}}'

PGPASSWORD=codock psql \
  -h 127.0.0.1 \
  -p 32769 \
  -U codock \
  -d codock

docker compose -p codock-validation-a \
  -f compose.yaml \
  -f codock.override.yaml \
  up -d --force-recreate --wait
```
