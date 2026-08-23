# Docker Runtime Validation

**Date**: 2026-08-12

**Host**: macOS arm64

**Docker context**: `orbstack`

**Docker client/server**: 29.4.0 / 29.4.0

**Docker Compose**: 5.1.2

This validation covers the Docker and host-network assumptions exercised on the current machine and the native OrbStack Linux VM recorded below.
It does not establish Docker Desktop, rootless Docker, or packaged release support.

## Release Matrix

| Operating system | Architecture | Docker distribution | Engine | Compose | Status | Evidence |
|---|---|---|---|---|---|---|
| macOS | arm64 | OrbStack | 29.4.0 | 5.1.2 | Partial | Source-development helper, full data plane, recovery, uninstall, and escape hatch passed; signed package remains open |
| macOS | amd64 | Docker Desktop | Pending | Pending | Not run | Dedicated release host required |
| macOS | arm64 | Docker Desktop | Pending | Pending | Not run | Dedicated release host required |
| Linux | amd64 | Native and rootless | Pending | Pending | Not run | Dedicated release host required |
| Linux | arm64 | Native rootful | 29.1.3 | 2.40.3 | Partial | Ubuntu 24.04 source-development install passed the helper-backed data path, recovery, uninstall, and escape hatch |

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

## 2026-08-19 US4 Volume Safety Slice

| Task | Result | Current-host evidence |
|---|---|---|
| T093 state coverage | PASS | State tests cover normal down retention, explicit deletion eligibility, random token persistence, ambiguous claims, external volumes, bind mounts, and refusal to promote non-owned data. |
| T098 repeated volume safety | PASS ON CURRENT HOST | OrbStack completed 20 of 20 normal trials in 4.604 seconds and 20 of 20 race-enabled trials in 8.225 seconds. Each trial deleted one exactly owned volume and preserved token-mismatched, external, bind-mounted, and other-environment data. |
| T101 claim lifecycle | PASS | Named-volume claims and random tokens commit before override generation. Existing and post-up Docker volumes are classified from current labels, and only observed owned claims become deletion candidates. |
| T103 verified deletion | PASS | Deletion re-inspects current Docker labels and requires the durable token plus matching Compose project, Compose volume, installation, and environment labels. Removal is non-forced. Label mismatches are persisted as ambiguous and preserved. |

Commands and outcomes:

```text
go test ./internal/state ./internal/reconcile -count=1                 PASS
go test -race ./internal/state ./internal/reconcile ./internal/docker \
  -count=1                                                            PASS
go test -tags=e2e ./test/e2e \
  -run '^TestOwnedVolumeDeletionSafetyTwentyTrials$' -count=1         PASS, 20/20, 4.604s
go test -race -tags=e2e ./test/e2e \
  -run '^TestOwnedVolumeDeletionSafetyTwentyTrials$' -count=1         PASS, 20/20, 8.225s
go test -tags=e2e ./test/e2e -count=1                                FAIL: open recovery scenarios
go test ./... -count=1                                               FAIL: open down contract stubs
go test -race ./... -count=1                                         FAIL: open down contract stubs
```

This section records current-host volume safety only.
At this point in the run, recovery and interruption evidence for T112 was still pending.
The full E2E command was also run.
It failed in the still-open recovery slice when Compose lost a container during recreation and when daemon-restart reconciliation returned a Compose lifecycle error.
The full default and race commands reached all package tests but could not build the still-open contract slice because its query stubs do not yet implement `SubmitDown`.
These failures do not affect the passing targeted volume-safety and race runs above.

## 2026-08-19 US4 Recovery and Interruption Slice

| Task | Result | Current-host evidence |
|---|---|---|
| T095 service recreation | PASS, 20/20 | OrbStack recreated a labeled Redis container 20 times. Docker events retained the environment label, inspection found the replacement container and ephemeral loopback port, and the same proxy listener returned `PONG` after each upstream rebind. The run took 35.976 seconds. |
| T096 restart recovery | PARTIAL | One container restart recovered in 17.228 seconds and one daemon restart rebuilt the host runtime and recovered in 13.39 seconds. Stable public endpoint records were unchanged. Docker restart was not run because `CODOCK_E2E_DOCKER_RESTART_COMMAND` was not set on a disposable host. |
| T097 interruption coverage | PASS, 20/20 | Twenty runs reopened SQLite after each of 14 up/down external phases. All 280 crash windows refused replay before observation. Destructive retries also refused to run without a fresh ownership check. The run took 3.394 seconds. |
| T104 event handling | PASS | Events are coalesced per environment. Replacement-ready events shorten the removal grace period, while stop and destroy events wait long enough to avoid racing Compose recreation. The event stream reconnects after Docker errors. |
| T105 startup restoration | PASS WITH INJECTED HOST ADAPTER | Startup queues one durable recovery operation for every retained `desired_state=up` environment. The daemon-restart test discarded the old gateway and TCP manager, then restored routes, resolver handoff, listeners, endpoint status, and reachability from Docker observation. The helper-backed alias and privileged listener paths remain gated. |
| T106 retries and blockers | PASS | Retry tests cover exponential bounded delays, persisted `next_attempt_at`, attempt limits, the 30-second recovery window, and terminal handling only for independently verified blockers. Blocked endpoints retain the typed reason in SQLite. |
| T107 external checkpoints | PASS | SQLite records applying, observed, and applied states with attempt counts, ownership verification, evidence digests, and timestamps. Up and down record every external phase. A restarted operation must observe current state before replay. |
| T112 current-host trials | PASS WITH OPEN PLATFORM GATES | Recovery recreation passed 20/20 in 35.976 seconds, interruption passed 20/20 in 3.394 seconds, and the 20-case volume-safety run passed in 4.516 seconds. Docker Desktop, Linux, helper-managed aliases, privileged listeners, and Docker daemon restart were not available. |

Commands and outcomes:

```text
go test ./... -count=1                                               PASS
go test -race ./internal/state ./internal/reconcile \
  ./internal/daemon ./internal/docker -count=1                       PASS
go test -tags=integration ./test/integration \
  -run '^TestManagedServiceRecreationEventRediscoversAndRebindsUpstream$' \
  -count=20                                                          PASS, 20/20, 35.976s
go test -tags=e2e ./test/e2e \
  -run '^TestCrashAfterEveryExternalPhaseObservesBeforeRetry$' \
  -count=20                                                          PASS, 20/20, 3.394s
go test -tags=e2e ./test/e2e \
  -run '^TestOwnedVolumeDeletionSafetyTwentyTrials$' -count=1        PASS, 20/20, 4.516s
go test -tags=e2e ./test/e2e \
  -run '^TestContainerRestartRebindsStableEndpointsWithinThirtySeconds$' \
  -count=1                                                           PASS, 17.228s
go test -tags=e2e ./test/e2e \
  -run '^TestDaemonRestartRestoresRoutesListenersAndStatusesWithinThirtySeconds$' \
  -count=1                                                           PASS, 13.39s
go vet ./...                                                         PASS
go build ./cmd/codock ./cmd/codock-host-helper                       PASS
```

The first combined 20-count restart command hit Go's default 10-minute timeout.
A rerun with a 20-minute test timeout exceeded the shell's 21m40s limit.
The split container-restart run then found OrbStack unresponsive during Docker Engine inspection, and `docker info` continued to time out afterward.
These are failed stress attempts, not recovery passes.
OrbStack was not restarted because this host does not provide the explicit disposable-host restart gate.

## 2026-08-19 US4 Down And Forget Slice

| Task | Result | Current-host evidence |
|---|---|---|
| T094 source and source-less cleanup | PASS ON ORBSTACK | The integration test removed an exactly labeled container and network, preserved its named volume, and refused the whole cleanup before mutation when another Compose resource had incomplete ownership labels. |
| T099 moved project and forget | PASS WITH INJECTED HOST ADAPTER | A project root was deleted after startup. Source-less `--volumes` failed without changing data, `--project --forget` removed owned runtime resources and generated artifacts, a repeated forget returned the same tombstone operation, and the moved root read the original PostgreSQL value. |
| T100 shutdown isolation | PASS WITH INJECTED HOST ADAPTER | Taking `payments/main` down left `payments/feature-auth` and its endpoints reachable. Main retained its allocation, returned to the same stable endpoint, and read its original PostgreSQL data after the next up. |
| T102 and T108-T111 down path | PASS | Unit and contract tests cover ownership-first ordering, endpoint withdrawal, retained allocations, preserved-volume results, exact source-less labels, bounded tombstones, daemon selection, CLI flags, JSON and human output, and exit codes 0, 1, 2, and 3. |

Commands and outcomes:

```text
go test ./... -count=1                                               PASS
go test -race ./... -count=1                                         PASS
go test -race -tags=integration ./test/integration \
  -skip '^TestLoopbackBindPlatformBehavior$' -count=1                 PASS, 28.715s
go test -tags=integration ./test/integration \
  -run '^TestSourceLessCleanupRequiresExactLabelsAndPreservesVolumes$' \
  -count=1                                                            PASS, 1.050s
go test -tags=e2e ./test/e2e \
  -run '^TestDownIsIsolatedAndRetainsEndpointAllocationAndData$' \
  -count=1                                                            PASS, 40.220s
go test -tags=e2e ./test/e2e \
  -run '^TestMovedProjectSourceLessForgetPreservesDataAndIsIdempotent$' \
  -count=1                                                            PASS, 15.767s
go test -tags=e2e ./test/e2e -count=1                                 TIMED OUT after 15m
go test -race -tags=e2e ./test/e2e \
  -run '^Test(DownIsIsolatedAndRetainsEndpointAllocationAndData|MovedProjectSourceLessForgetPreservesDataAndIsIdempotent)$' \
  -count=1                                                            TIMED OUT after 10m
go test -tags=integration ./test/integration \
  -run '^Test(ComposeDownPreservesNamedVolumeByDefault|SourceLessCleanupRequiresExactLabelsAndPreservesVolumes)$' \
  -count=1                                                            BLOCKED: Docker prerequisite timed out
go vet ./...                                                          PASS
go build ./cmd/codock ./cmd/codock-host-helper                       PASS
```

The two aggregate E2E attempts overlapped a separate 20-trial recovery run in the same worktree.
That run continuously recreated the same Docker project and left Docker inspection blocked during both attempts.
The targeted down and forget journeys passed before that workload started; the aggregate timeout is recorded rather than treated as a product pass.
After the recovery run ended, OrbStack remained unresponsive and both targeted integration tests timed out in the Docker prerequisite.
Docker was not restarted because that would disrupt unrelated local workloads.

This evidence is limited to macOS arm64, OrbStack, and the injected host adapter.
The helper-backed macOS path and the release-host matrix remain open.

## 2026-08-19 US5 Diagnostics Slice

| Task | Result | Current-host evidence |
|---|---|---|
| T113-T114 validation and status contracts | PASS | Contract tests cover exact manifest and Compose resources, sorted service alternatives, close-match suggestions, target ports, unsafe publications, global names, unsupported networks, service failures, partial endpoints, and the release `ready`, `degraded`, and `failed` definitions. |
| T115-T116 daemon and CLI contracts | PASS | The doctor route returns ordered, credential-safe checks with duration, impact, remediation, and warning confidence. Human and one-value JSON output keep primary results on stdout, leave stderr empty on completed diagnostics, exit 1 for failed checks, and exit 0 for warnings. |
| T117 injected integration | PASS | Injected boundaries cover Docker, Compose, daemon protocol, private permissions, helper, loopback, port 80, resolver, gateway, TCP, retained roots, endpoint reachability, VPN, and rootless Docker. Confirmed failures are failed checks. Unconfirmed VPN and rootless limitations remain warnings. |
| T118 and T127 scripted failures | PASS, AUTOMATED | All five SC-008 scripts identify the resource and next action. This is automated contract evidence, not the ten-participant usability result required by SC-008. |
| T119-T126 implementation | PASS | Actionable problems flow through validation, operations, `up`, `down`, recovery, `ps`, and endpoint responses. The daemon exposes `POST /v1/doctor`, and the CLI renders human and JSON results without internal bindings. |

Scripted outcomes:

| Failure | Resource | Impact | Remediation | Classification |
|---|---|---|---|---|
| Manifest service typo | `endpoints.db.service` | Startup cannot map the endpoint to Compose | Use the suggested `database` service or one of the sorted available services | Confirmed validation failure |
| Docker unavailable | `docker_engine` | Compose services cannot start or recover | Start Docker, wait for it to become ready, then rerun doctor | Failed check |
| HTTP listener conflict | `127.0.0.1:80` | HTTP endpoints cannot be advertised | Stop the conflicting listener or repair helper enrollment, then rerun doctor | Failed check |
| Resolver failure | `dev.test` | Stable endpoint names do not resolve | Repair managed resolver state, then rerun doctor | Failed check |
| Partial endpoint startup | Exact endpoint when state provides it; otherwise `tracked endpoints` | One or more advertised endpoints cannot be used | Fix the endpoint blocker and rerun `codock up` | Failed check; environment is `degraded` if another endpoint works |
| Possible VPN overlap | `127.80.0.0/16` | Loopback routing may be affected | Disconnect the VPN and rerun doctor to verify | Warning, `suspected` confidence |
| Rootless Docker | Selected local Docker context | Host publication behavior may be restricted | Verify port 80 and canonical TCP listeners | Warning, `likely` confidence |

Checks run in this order: platform, architecture, Docker Engine, Docker Compose, Docker context, rootless Docker, daemon protocol, private permissions, host helper, loopback range, port 80, resolver, gateway, TCP forwarding, retained roots, endpoint reachability, and VPN overlap.

Commands and outcomes:

```text
go test ./... -count=1                                               PASS
go test -race ./... -count=1                                         PASS
go test ./test/contract -count=1                                     PASS
go test -tags=integration ./test/integration \
  -run '^TestDoctorInjectedCapabilityBoundaries$' -count=1           PASS
go test -tags=integration ./test/integration \
  -run '^Test(DoctorInjectedCapabilityBoundaries|EnvironmentReservation|MachineOutput|HTTPGateway$|TCPProxyPreservesBidirectionalForwardingAndHalfClose|TCPProxyReplacesUpstreamForNewConnections|TCPProxyCancellationClosesListenerAndActiveConnections)' \
  -count=1                                                            PASS
go test -tags=e2e ./test/e2e \
  -run '^TestSC008ScriptedFirstUserFailures$' -count=1                PASS
go vet ./...                                                          PASS
```

The full Docker-tagged integration attempt timed out after 120 seconds.
`docker info` returned client 29.4.0 and context `orbstack`, but its server section did not return within 20 seconds.
Docker-backed checks are therefore unavailable for this slice, not skipped or reported as passing.
The injected Docker boundary still ran and verified the required failed status, impact, and startup remediation.
One aggregate unit attempt also stalled while entering the existing untagged gateway integration package.
That package passed alone in 0.546 seconds, and the full unit command then passed on a clean rerun.

## 2026-08-20 US6 Host Helper And Local User Security Slice

Host: macOS 26.5.2 arm64 with Go 1.26.6.
All host files and sockets used isolated roots under the test temporary directory or `/tmp`.
The tests did not change `/etc/hosts`, loopback aliases, system services, privileged ports, or installed helper files.

| Task | Result | Current-host evidence |
|---|---|---|
| T128 host-helper spikes | PASS IN TEMP ROOTS | Fixed-path signer trust and rejection, administrator-only enrollment and replacement refusal, subprocess peer rejection, Unix descriptor passing to a live high-port listener, 19 atomic hosts replacements with concurrent reads, restart resumption, and receipt-backed uninstall passed under `-race`. The loopback command runner was isolated, so no host alias changed. |
| T132 local-user security | PASS WITH CROSS-UID GATE | Daemon and helper sockets were `0600`; state and receipt files, the database lock, and the generated override were `0600`; private state, runtime, and artifact directories were `0700`. Owner subprocesses reached both APIs. The current process was not root, so credential-switched UID 65534 file and socket denial checks did not run; they remain enabled for root release-host runs. |

Commands and outcomes:

```text
go test -tags=integration ./test/integration \
  -run '^Test(HostHelperSpike|LocalUserSecurity)' -count=1 -v          PASS, 1.140s
go test -race -tags=integration ./test/integration \
  -run '^Test(HostHelperSpike|LocalUserSecurity)' -count=1 -v          PASS, 6.044s
go test -race ./... -count=1                                          PASS
go vet -tags=integration ./test/integration                           PASS
```

The focused runs executed all host-helper scenarios and the owner-side permission checks.
They also executed peer rejection in a subprocess after broadening the test socket mode, which verifies credential checks independently of filesystem access.
Actual cross-account filesystem and private-socket denial needs a root test runner that can set subprocess credentials.

## 2026-08-20 US6 Adoption And Uninstall Slice

Host: macOS arm64 with OrbStack Engine 29.4.0 and Docker Compose 5.1.2.
Docker and Compose operations used real resources.
Resolver, listener, gateway, setup, and uninstall host operations used injected temporary-directory adapters.

| Task | Result | Current-host evidence |
|---|---|---|
| T129 security spikes | PARTIAL, EXTERNAL PEER BLOCKED | Injected VPN overlap and rootless Docker checks returned actionable warnings with confidence. A cached BusyBox container ran with `--network none` and made no request to the rejecting proxy. The external-peer test started a wildcard control listener and a loopback-only listener, but an OrbStack container could not reach the wildcard listener through the host LAN address. The test skipped before testing the loopback listener because refusal without a reachable control is not isolation evidence. |
| T135 adoption security | PASS WITH INJECTED HOST OPERATIONS | With fixture images preinstalled and outbound HTTP, HTTPS, and standard proxy traffic sent to a rejecting local proxy, real Compose up, ps, endpoint, down, and re-up succeeded. The proxy observed no request. Standard `docker ps`, `docker inspect`, and `docker logs` found all four managed containers. Container mounts had no Docker socket or `/run/docker` control path, and container environments had no `DOCKER_HOST`. |
| T136 setup and uninstall | PASS WITH INJECTED HOST OPERATIONS AND REAL COMPOSE | Repeated filesystem-backed setup returned `unchanged` for all four steps. Uninstall resumed after an injected helper interruption, removed the digest-matching artifact, retained and reported modified generated and host artifacts, and preserved project data. A real Codock up/down created and retained a named volume; ordinary `docker compose -p escape-hatch` then started the unchanged source project, read the retained marker, and served the expected response. |
| T148 release-target run | PARTIAL, TASK OPEN | The focused setup, security, offline, uninstall, inspection, and ordinary-Compose suites passed on this macOS arm64 OrbStack host. No Docker Desktop or native Linux release target was available, so the release matrix requirement remains open. |

Commands and outcomes:

```text
go test -tags=integration ./test/integration \
  -run '^TestSecuritySpike' -count=1 -v                         PASS with external-peer skip, 4.275s
go test -race -tags=integration ./test/integration \
  -run '^TestSecuritySpike' -count=1 -v                         PASS with external-peer skip, 2.321s
go test -tags=e2e ./test/e2e \
  -run '^TestAdoptionSecurityUsesOrdinaryDockerWithoutSocketInjectionOrTelemetry$' \
  -count=1 -v                                                   PASS, 32.486s
go test -tags=e2e ./test/e2e \
  -run '^Test(RepeatedSetupConvergesThroughInjectedHostOperations|InterruptedUninstallPreservesModifiedArtifactsAndProjectData|OrdinaryComposeWithRecordedProjectNamePreservesCodockData)$' \
  -count=1                                                      PASS, 25.273s
go test -race -tags=e2e ./test/e2e \
  -run '^Test(AdoptionSecurityUsesOrdinaryDockerWithoutSocketInjectionOrTelemetry|RepeatedSetupConvergesThroughInjectedHostOperations|InterruptedUninstallPreservesModifiedArtifactsAndProjectData|OrdinaryComposeWithRecordedProjectNamePreservesCodockData)$' \
  -count=1                                                      PASS, 59.520s
go test ./... -count=1                                          PASS
go vet ./...                                                    PASS
```

The proxy test covers clients that honor the standard proxy environment.
It is not packet-capture evidence and the host network was not physically disconnected.
External-peer LAN validation still needs a physical peer or a Linux network namespace with a working positive control.

## 2026-08-20 US6 Project Input And Credential Safety Slice

| Task | Result | Current-host evidence |
|---|---|---|
| T133 hostile project input | PASS | Integration tests rejected escaping, dynamic, oversized, control-character, and symlinked inputs. Shell metacharacter and option-like filenames reached Compose only through absolute private FIFO arguments, and a source-to-symlink swap failed the digest recheck. |
| T134 credential safety | PASS | A Compose stderr canary was redacted. Compose credentials remained out of SQLite, generated overrides, endpoint output, doctor responses, and structured logs. Credential-shaped resource metadata was rejected, while persisted status and failure text was redacted. |

The tests exposed three leaks before passing.
Manifest loading followed a symlink and reconciliation performed an unbounded preliminary manifest read.
Compose capture retained raw subprocess stderr, and low-level state writes accepted credential-bearing metadata and free-form status text.
Manifest snapshots now use bounded no-follow reads, Compose capture redacts stderr, and state rejects or redacts credential-bearing values at the persistence boundary.

Commands and outcomes:

```text
go test ./... -count=1                                               PASS
go test ./test/contract -count=1                                    PASS
go test -tags=integration ./test/integration \
  -run 'TestHostileManifestInputsAreRejected|TestManifestLoadRefusesSymbolicLinks|TestComposeControlPathsCannotInjectOptionsOrShellCommands|TestComposeCaptureRejectsSymlinkSwapOversizeAndControlPaths|TestCredentialCanary' \
  -count=1                                                          PASS
go test -race -tags=integration ./test/integration \
  -run 'TestHostileManifestInputsAreRejected|TestManifestLoadRefusesSymbolicLinks|TestComposeControlPathsCannotInjectOptionsOrShellCommands|TestComposeCaptureRejectsSymlinkSwapOversizeAndControlPaths|TestCredentialCanary' \
  -count=1                                                          PASS, 5.522s
go test -race ./... -count=1                                        PASS
go vet ./...                                                        PASS
```

## 2026-08-20 Command Performance

Host: Apple M4 Pro, macOS 26.5.2 arm64, 14 logical CPUs, 24 GB RAM, and Go 1.26.6.
This host does not match the SC-007 release-reference configuration of four logical CPUs and 8 GB available memory.

The fixture contains one tracked project, 10 active environments, and 100 available TCP endpoints in SQLite.
Each timed trial starts a fresh test subprocess, performs the daemon handshake over a Unix socket, runs the CLI command, and ends after complete JSON output.
The doctor fixture runs 17 independent local probes with 125 ms latency each so scheduling cost remains visible and repeatable without relying on the host's current Docker state.

| Command | Trials | Under 2 seconds | Minimum | p50 | p95 | p99 | Maximum |
|---|---:|---:|---:|---:|---:|---:|---:|
| `ps --json` | 100 | 100 | 26.126 ms | 27.108 ms | 29.419 ms | 30.281 ms | 30.623 ms |
| `endpoint endpoint-00 --format json` | 100 | 100 | 25.800 ms | 27.062 ms | 31.602 ms | 32.877 ms | 34.485 ms |
| `doctor --json` | 100 | 100 | 154.251 ms | 164.989 ms | 171.501 ms | 173.915 ms | 175.516 ms |

Before optimization, one in-process command benchmark took 1.069 ms for `ps`, 0.585 ms for `endpoint`, and 2.142 seconds for `doctor`.
The query and daemon serialization paths were already well below the limit, so they were left unchanged.
Running independent diagnostic checks concurrently reduced the comparable 10-iteration doctor mean to 126.421 ms while preserving report order.

The process-level benchmark ran each command 100 times:

```text
BenchmarkCommands/ps-14             100    29.339303 ms/op
BenchmarkCommands/endpoint-14       100    28.585200 ms/op
BenchmarkCommands/doctor-14         100   156.883574 ms/op
```

Commands and outcomes:

```text
go test ./test/performance -run '^TestCommandLatencyDistributions$' \
  -count=1 -v                                                   PASS, 100/100 each under 2s
go test ./test/performance -run '^$' -bench '^BenchmarkCommands$' \
  -benchtime=100x -count=1                                     PASS
go test -race ./internal/diagnostics -count=10                 PASS
go test ./... -count=1                                         PASS
go test -race ./... -count=1                                   PASS; timing distribution skipped under race instrumentation
go vet ./...                                                   PASS
```

The first full race run timed out after four minutes while executing the 300 race-instrumented timing subprocesses.
Timing under race instrumentation is not valid performance evidence, so the distribution test now skips under `-race`; fixture shape, complete command output, helper subprocess, and concurrent diagnostics still run in the race suite.
At the time of this unconstrained run, T149 and T150 remained open because this was not the required four-core, 8-GB release-reference host.
The test subprocess is also larger than the release CLI binary, so its startup measurement is conservative but not a substitute for the release-host run.

## 2026-08-20 T150 Constrained Command Performance

The existing 100-trial process-level validation ran again in an OrbStack container with the SC-007 resource envelope.
The physical host was an Apple M4 Pro running macOS 26.5.2 arm64 with 14 logical CPUs, 24 GB RAM, and an internal APFS solid-state disk.
OrbStack 2.2.3 provided Docker Engine 29.4.0 through a VM configured with 14 CPUs and 12,288 MiB RAM.
The test container used Linux arm64, `golang:1.26.6-bookworm` at image ID `sha256:00b8e454423d4e6ec2f5e6abd937df71dcbc7e5b0e1ff2424adf51452a01716c`, and the host SSD-backed source mount.

Docker inspection after the run reported `CpusetCpus=0-3`, `NanoCpus=4000000000`, `Memory=8589934592`, `MemorySwap=8589934592`, `GOMAXPROCS=4`, and exit code 0.
The equal memory and memory-plus-swap limits prevented swap use.
The container had no network access.
The fixture process, daemon, and every timed CLI subprocess shared the same cgroup and inherited `GOMAXPROCS=4`.

| Command | Trials | Under 2 seconds | Minimum | p50 | p95 | p99 | Maximum |
|---|---:|---:|---:|---:|---:|---:|---:|
| `ps --json` | 100 | 100 | 6.215 ms | 8.914 ms | 14.167 ms | 14.988 ms | 16.134 ms |
| `endpoint endpoint-00 --format json` | 100 | 100 | 5.535 ms | 8.522 ms | 11.135 ms | 13.808 ms | 14.276 ms |
| `doctor --json` | 100 | 100 | 136.102 ms | 142.263 ms | 146.938 ms | 149.458 ms | 149.927 ms |

All three p95 values were below two seconds, and every command completed under the threshold in all 100 trials.
This meets the SC-007 trial count and latency threshold within the specified four-CPU and 8-GB resource envelope.

The constrained 100-iteration benchmark reported:

```text
BenchmarkCommands/ps-4             100     9.939112 ms/op
BenchmarkCommands/endpoint-4       100     9.093117 ms/op
BenchmarkCommands/doctor-4         100   143.197513 ms/op
```

The CPU profile contained 290 ms of samples over 16.65 seconds.
`ListEnvironments` accounted for 50 ms cumulative CPU across 100 `ps` calls, and daemon JSON encoding accounted for 10 ms.
No diagnostic runner function registered a CPU sample.
The allocation profile attributed 8,194 KiB to `ListEnvironmentReadModels` across 100 `ps` calls, about 82 KiB per call.
These costs were too small to justify changing state queries or daemon serialization.
The existing concurrent diagnostic runner remained within one 125 ms probe interval, so no diagnostic scheduling change was needed.

SQLite `EXPLAIN QUERY PLAN` showed that `ps` used an environment identity index, `projects(id)`, `services_environment`, and `endpoints_environment`, followed by a temporary B-tree for output ordering.
The endpoint query used the unique `(environment_id, logical_name)` index.
Filtered `ps` retained the same plan because of its optional predicates, but its measured margin did not justify splitting the query.

Commands and outcomes:

```text
docker run --name codock-t150-cpuset-validation \
  --cpuset-cpus=0-3 --cpus=4 --memory=8g \
  --memory-swap=8g --network none -e GOMAXPROCS=4 ... \
  golang:1.26.6-bookworm \
  go test ./test/performance -run '^TestCommandLatencyDistributions$' \
  -count=1 -v                                                   PASS, 100/100 each under 2s

go test -c -o /artifacts/performance.test ./test/performance
/artifacts/performance.test -test.run=^$ \
  -test.bench='^BenchmarkCommands$' -test.benchtime=100x \
  -test.count=1 -test.cpuprofile=/artifacts/cpu.pprof \
  -test.memprofile=/artifacts/mem.pprof                         PASS

go test ./internal/state -run '^TestT150QueryPlans$' \
  -count=1 -v                                                   PASS, temporary bind-mounted inspection test
```

Constraint caveat: this was not a physical four-core, 8-GB computer.
It was a Linux arm64 container on a 14-core, 24-GB macOS host.
Docker confined it to VM logical CPUs 0-3, enforced a four-CPU aggregate quota and an 8-GiB hard memory limit, and `GOMAXPROCS=4` limited Go scheduling.
This is credible constrained SC-007 evidence, but it does not validate native macOS packaging or the wider release matrix.

## 2026-08-20 T154 Quickstart Run

This run attempted every command and scenario in `quickstart.md` on the current host.
Real Docker and Compose resources were used where possible.
Setup, helper, resolver, loopback, low-port listener, hosts, doctor-failure, and uninstall host operations used injected test boundaries and temporary roots.
No command used `sudo`, changed `/etc/hosts`, or added a `lo0` alias.

Host facts:

| Check | Result | Evidence |
|---|---|---|
| Release host | PASS | macOS 26.5.2 arm64, Apple M4 Pro, Go 1.26.6 |
| Docker | PASS | OrbStack context; client and server 29.4.0, API 1.54 |
| Compose | PASS | Docker Compose 5.1.2 |
| Source clients | PARTIAL | `curl` 8.7.1 and `psql` 16.15 were installed. Host `redis-cli` was absent, so Redis CLI checks used `redis-cli` 7.4.10 from the cached `redis:7-alpine` image. |
| Cached fixtures | PASS | `busybox:1.37`, `postgres:16-alpine`, and `redis:7-alpine` were present before offline tests |
| Privileged host state | PASS, NOT MUTATED | Post-run `ifconfig lo0` showed only `127.0.0.1/8`; `/etc/hosts` SHA-256 was `7876bcd13c38a90fa6b6abd2585e9ad4b4d54b255be24e389d6d856cf702cec5`. All helper hosts and loopback runners used temporary paths or injected command runners. |

### Build and aggregate commands

| Command | Result | Evidence |
|---|---|---|
| `make build` | PASS | Built `bin/codock` and `bin/codock-host-helper` |
| `make test` | PASS | All default packages passed; performance package completed in 23.092s |
| `go test ./test/contract -count=1` | PASS | Contract package passed in 1.190s |
| `make integration` | FAIL, EXPECTED HOST GATE | All reported packages passed except `TestLoopbackBindPlatformBehavior/with_explicit_32_aliases`. `lo0` lacked `127.80.1.10/32` and `127.80.1.11/32`; no aliases were added. |
| `go test -tags=integration ./test/integration -skip '^TestLoopbackBindPlatformBehavior$' -count=1 -v` | FAIL | Most supported tests passed, but `TestComposeCapturedGraphCanonicalRuntime` failed because `ROOT_IMAGE` was missing and `TestComposePrivateStreamsAndCanonicalLifecycleHandoff` received truncated canonical JSON. |
| Focused private-stream rerun | FAIL | The captured-graph test passed in 12.33s. The private-stream lifecycle test failed again with truncated canonical JSON, then a second isolated attempt timed out after 300s and left one Compose child, which was terminated. |
| `make e2e` | FAIL | The aggregate run failed after 230.503s. Local-only and standard-client tests received PostgreSQL startup EOFs. |
| Focused failed-E2E rerun | PASS | `TestExternalDockerPeerCannotReachLocalOnlyEndpoints` and `TestEndpointDiscoveryWorksWithCurlPsqlAndRedisCLI` both passed in 31.735s after OrbStack was found stopped and started again. The original aggregate failures remain recorded. |

OrbStack stopped after the timed-out private-stream test and its Docker socket disappeared.
`orb status` reported `Stopped`; after terminating only the orphaned Compose process, `orb start` restored Engine 29.4.0.
No project containers were present when the engine returned.

### Command and scenario ledger

| Quickstart command or scenario | Result | Command or test evidence |
|---|---|---|
| Build binaries | PASS | `make build` |
| Unit tests | PASS | `make test` |
| Contract tests | PASS | `go test ./test/contract -count=1` |
| Full integration command | FAIL | `make integration`; explicit helper-backed macOS alias capability failure |
| Supported integration command | FAIL | Supported run excluding only the alias capability test reached all tests but hit the two private-stream failures above |
| Full E2E command | FAIL WITH FOCUSED PASS | `make e2e`; two PostgreSQL EOFs, followed by a passing focused rerun |
| `codock setup`, including preview, enrollment, repeat, and fixed elevation target | PASS WITH INJECTED HOST OPERATIONS | `go test ./internal/cli -count=1 -v`; focused contract run; `TestRepeatedSetupConvergesThroughInjectedHostOperations` |
| Real packaged-helper setup | BLOCKED | No trusted packaged helper or administrator-reviewed real-host install target is installed. Running the source binary against real host paths would violate this run's safety boundary. |
| `codock doctor` and `codock doctor --json` | PASS WITH INJECTED BOUNDARIES | CLI golden tests passed; `TestDoctorInjectedCapabilityBoundaries` ran healthy baselines and every injected failure |
| Private state and sockets against another UID | BLOCKED AFTER ATTEMPT | Owner modes and subprocess API access passed. `TestLocalUserSecuritySocketStateHelperReceiptAndArtifactPermissions` reported that credential-switched cross-UID checks require a root test runner. |
| Prepare conflicting fixtures and source checksums | PASS | Committed project A and B fixtures contain all four fixed ports and valid manifests; the multi-project E2E checked every source checksum before and after use |
| Absolute, parent-traversing, dynamic, symlinked, oversized, control-character, shell, and option-like inputs | PASS | Hostile-input integration tests rejected each case before lifecycle mutation |
| `codock up` for project A and B | PASS, 20/20 | `TestTwoConflictingProjectsExposeEightStableEndpointsWithoutSourceMutation -count=20`; 567.885s |
| Stable endpoint names and no upstream binding disclosure | PASS | Multi-project E2E asserted eight canonical endpoint responses and rejected internal binding fields in output |
| Ordinary Docker inspection and logs | PASS | Multi-project and adoption E2Es found labeled containers with `docker ps`, `docker inspect`, and `docker logs` |
| HTTP routing for all four quickstart hostnames | PASS WITH INJECTED RESOLVER/LISTENER | Multi-project E2E returned each fixture identity through real Caddy routes |
| Response streaming, request streaming, SSE, WebSocket, large upload, and live route replacement | PASS | Focused `TestHTTPGatewaySpike`; all seven subtests passed in 0.02s, including the 8 MB upload |
| PostgreSQL same-port isolation | PASS WITH INJECTED LISTENERS | Multi-project E2E wrote and read distinct project data; focused TCP proxy PostgreSQL isolation passed; the standard-client E2E passed with `psql` after its aggregate EOF |
| Redis same-port isolation | PASS WITH INJECTED LISTENERS | Multi-project E2E wrote and read distinct Redis values; focused TCP proxy Redis isolation passed; cached-image `redis-cli` returned `PONG` in the standard-client E2E |
| `codock up --env main` and `codock up --env feature-auth` | PASS, 20/20 | `TestMainAndFeatureEnvironmentIsolationAndConcurrency -count=20`; 516.191s |
| Environment hostname, PostgreSQL, Redis, network, and volume isolation | PASS, 20/20 | The same 20-trial E2E checked all endpoint names, data values, Compose projects, networks, and volumes |
| Concurrent unrelated mutations and same-environment FIFO | PASS | Focused worker and maintenance tests passed for bounded parallel work, same-environment order, durable resume, and queue draining |
| `codock ps` and exact JSON filters | PASS WITH INJECTED DAEMON | CLI and daemon query contract tests passed human output, one-value JSON, exact equality filters, streams, and exit codes |
| All `codock endpoint db` formats | PASS WITH INJECTED DAEMON | Address, URL, JSON, env, HTTP port-80, missing-scheme, and credential-omission golden tests passed |
| Recreate a managed service 20 times | PASS, 20/20 | `TestContainerRestartRebindsStableEndpointsWithinThirtySeconds -count=20`; 314.792s |
| Restart Codock 20 times | PASS, 20/20 WITH INJECTED HOST ADAPTER | `TestDaemonRestartRestoresRoutesListenersAndStatusesWithinThirtySeconds -count=20`; 303.231s |
| Restart Docker 20 times | BLOCKED, 20/20 ATTEMPTED | `TestDockerRestartRestoresStableEndpointsWithinThirtySeconds -count=20 -v` skipped each attempt because `CODOCK_E2E_DOCKER_RESTART_COMMAND` is allowed only on a disposable release host |
| Verified listener conflict during recovery | PASS WITH INJECTED FAILURE | Doctor and scripted diagnostic tests returned failed/degraded status with exact resource, impact, and remediation |
| Local-only HTTP, PostgreSQL, and Redis from a Docker peer | PASS ON ORBSTACK AFTER FOCUSED RERUN | `TestExternalDockerPeerCannotReachLocalOnlyEndpoints` proved local reachability and peer refusal for all three protocols |
| Physical LAN or positive-control external peer | BLOCKED AFTER ATTEMPT | `TestSecuritySpikeExternalDockerPeerCannotReachLoopbackListener` started wildcard and loopback listeners, but the OrbStack peer could not reach the wildcard control through the host LAN address, so the test skipped before claiming isolation |
| Normal down/up preserves data and the other environment | PASS | `TestDownIsIsolatedAndRetainsEndpointAllocationAndData`; 39.27s |
| `codock down --volumes` removes only exactly owned data | PASS, 20/20 | `TestOwnedVolumeDeletionSafetyTwentyTrials`; 20 owned volumes removed and ambiguous, external, replacement, bind, and other data preserved in 4.228s |
| Four named volume crash windows | FAIL, ATTEMPTED BUT NOT FULLY INJECTED | The 20-trial volume test and 20-count external-phase test were run. They cover durable claims, unobserved preservation, exact-label reinspection, not-found convergence, and mismatched replacement data, but no test injects process death at each of the four exact Compose/deletion boundaries named by the quickstart. |
| Interrupt up/down after every external phase | PASS, 20/20 | `TestCrashAfterEveryExternalPhaseObservesBeforeRetry -count=20`; all 14 phases passed on every run in 2.910s |
| Missing service, unsupported manifest, unsafe publication, global names, host network, and external network diagnostics | PASS | Focused contract tests ran every listed validation problem and checked corrective fields |
| Docker unavailable, remote/restricted context, listener conflict, resolver failure, partial startup, and VPN suspicion | PASS WITH INJECTED FAILURES | Doctor integration and SC-008 scripted E2E tests passed; VPN and rootless uncertainty remained warnings |
| Hostile input and credential tracing through state, output, diagnostics, artifacts, and logs | PASS | Focused hostile-input and credential-canary integration tests passed |
| Project containers receive no Docker control path | PASS | Adoption E2E inspected every mount and environment and found no Docker socket, `/run/docker`, or `DOCKER_HOST` |
| Offline setup/up/ps/endpoint/doctor/down/recovery behavior | PASS WITH REJECTING PROXY BOUNDARY | Cached-image security test and adoption E2E passed with standard proxy variables pointed at a rejecting local proxy; zero proxy requests were observed |
| 10 environments, 100 endpoints, 100 command trials | PASS ON CURRENT HOST | `TestCommandLatencyDistributions`; all 100 `ps`, endpoint, and doctor trials completed under two seconds in 22.229s |
| SC-007 reference-host performance criterion | PASS WITH CONSTRAINED ORBSTACK EVIDENCE | All 100 trials for each command passed in a container limited to four CPUs and 8 GiB, with `GOMAXPROCS=4`; see the physical-host caveat above |
| Multi-project and parallel-environment release repetition | PASS ON CURRENT MATRIX ENTRY | Both E2Es passed 20/20; other release targets remain unavailable |
| SC-006, SC-008, and SC-012 participant protocol | BLOCKED AFTER EVIDENCE CHECK | `usability-validation.md` is absent. The explicit file check failed, and no ten-participant timing, diagnostic, task-order, or preference evidence exists. Automated SC-008 scripts passed but do not replace participants. |
| `codock uninstall` twice | PASS WITH INJECTED HOST OPERATIONS | CLI, daemon, maintenance, host-helper, and E2E uninstall tests passed attachment/idempotency, interruption resume, verified removal, conflict preservation, and project-data retention |
| Ordinary Compose escape hatch | PASS WITH REAL COMPOSE | `TestOrdinaryComposeWithRecordedProjectNamePreservesCodockData`; unchanged source started with the recorded project name and read the retained marker |
| Moved-project `--forget`, repeat, identity reuse, and source-less volume refusal | PASS | `TestMovedProjectSourceLessForgetPreservesDataAndIsIdempotent`; 17.01s |
| Queued up/down/setup/uninstall ordering and closed intake | PASS WITH INJECTED QUEUES | Focused state, daemon, and reconcile maintenance tests passed FIFO drain, accepted retry, uninstall-last ordering, closed mutation/setup intake, and prevention of late resource creation |
| Docker Desktop, native Linux, rootless Linux, and other release hosts | BLOCKED | Only the current macOS arm64 OrbStack matrix entry was available |

Focused data-plane confirmation:

```text
go test -tags=integration ./test/integration \
  -run '^Test(HTTPGatewaySpike|TCPProxySpikePreservesBidirectionalForwardingAndHalfClose|TCPProxySpikeForwardsPostgreSQL|TCPProxySpikeForwardsRedis|TCPProxyIsolatesPostgreSQLOnCanonicalPort|TCPProxyIsolatesRedisOnCanonicalPort)$' \
  -count=1 -v                                                     PASS, 7.302s
```

The current-host quickstart inventory is complete: each item has a PASS, FAIL, or BLOCKED result backed by an attempted command or test.
This closes T154 as an execution task, but it does not approve a release.
The exact volume crash-window gap, signed macOS package path, installed recovery matrix, physical-peer gate, remaining release hosts, and participant protocols remain open.

## 2026-08-20 macOS Source-Development Run

This run used macOS 26.5.2 arm64 with OrbStack Engine 29.4.0 and Docker Compose 5.1.2.
Both Codock binaries were built locally with the `source-development` profile.
The installer used the fixed source helper, LaunchDaemon, and LaunchAgent paths.

The first installation attempts found three host-only defects.
launchd did not inherit a PATH containing Docker, the helper runtime directory inherited `Umask=077` and blocked access to the enrolled user's socket, and loopback aliases were created as `/8` instead of `/32`.
After those fixes, setup returned `ready` and all 17 doctor checks returned `ok`.

| Scenario | Result | Evidence |
|---|---|---|
| Helper and service permissions | PASS | The helper and LaunchDaemon were root-owned; receipts were root-owned 0600 files; the helper socket was owned by the enrolled user with mode 0600 |
| macOS loopback aliases | PASS | Four simultaneous endpoint aliases appeared on `lo0` with `netmask 0xffffffff` and were removed during uninstall |
| Privileged HTTP listener | PASS | The helper transferred `127.0.0.1:80` to the user daemon; Caddy served both projects by exact hostname |
| Two conflicting projects | PASS | Two `/tmp` fixture copies reached `ready` with eight endpoints while Docker used distinct random `127.0.0.1` publications |
| HTTP routing | PASS | Web and API hostnames for both projects returned their distinct fixture identities |
| PostgreSQL isolation | PASS | Both canonical port 5432 endpoints stored and returned their own project value |
| Redis isolation | PASS | Both canonical port 6379 endpoints stored and returned their own project value |
| Selective down | PASS | Stopping project A removed its names, aliases, and listeners while project B continued serving all three protocols |
| LaunchAgent restart recovery | PASS | Restarting the user daemon restored project B's HTTP and TCP endpoints from persisted desired state |
| Diagnostics | PASS | `codock doctor --json` returned `status: ok` with all 17 checks passing |
| Installed uninstall | PASS after retry fix | Cleanup removed aliases, hosts entries, helper files, receipts, generated overrides, user service, and runtime directories while preserving project source and Docker resources |
| Repeated uninstall | PASS | A residual historical artifact receipt was requeued after the retry fix, converged to `removed`, and a later invocation returned the durable result without a daemon |
| Ordinary Compose escape hatch | PASS | The unchanged project B source started with plain `docker compose`; HTTP, PostgreSQL, and Redis worked on ports 3000, 8080, 5432, and 6379 |
| Final host cleanup | PASS | The LaunchAgent and LaunchDaemon were absent, `lo0` contained no Codock aliases, managed names no longer resolved, and validation containers were removed |

The LaunchAgent cannot read projects beneath `~/Documents` when the source-development binary lacks an app bundle with the relevant macOS privacy grant.
The daemon foreground fallback worked there, and the release quickstart's `/tmp` fixture copies worked through launchd.
This is a development-profile limitation, not evidence for the future signed app package.

This run does not validate a signed or notarized `.pkg`, Docker Desktop, another macOS release, a Docker daemon restart, or physical-peer LAN isolation.

## 2026-08-20 Native Linux Source-Development Run

This run used a dedicated OrbStack machine named `codock-linux`:

| Component | Value |
|---|---|
| OS | Ubuntu 24.04.4 LTS |
| Architecture | arm64 |
| Kernel | `7.0.14-orbstack-00380-ga7e0a2dc9535` |
| Docker Engine | 29.1.3, installed and running inside the VM |
| Docker Compose | 2.40.3 |
| Go | 1.26.6, installed inside the VM |
| Install profile | `source-development` |

The binaries were built inside the VM.
The installer placed the root helper at `/usr/local/libexec/codock-host-helper`, installed `codock-host-helper-source.service`, enrolled UID 501, and started the per-user daemon with systemd.
The helper files were root-owned with modes 0755 and 0644.
Enrollment and runtime receipts were root-owned 0600 files.
The helper socket was owned by the enrolled user with mode 0600.

| Scenario | Result | Evidence |
|---|---|---|
| Native repository test run | PASS | `go test ./...` passed natively before installation; the repository-wide race suite had already passed on the host for the same commit |
| Repeated source installation | PASS | Reinstall replaced both binaries, refreshed artifact digests through enrollment, restarted the user daemon, and returned setup `ready` |
| Setup and diagnostics | PASS | `codock setup` returned `ready`; all 17 `codock doctor` checks returned `ok` |
| Two conflicting projects | PASS | Projects A and B ran together with eight available endpoints while Docker published only random `127.0.0.1` ports |
| HTTP routing | PASS | The four canonical port 80 hostnames returned the distinct fixture identities |
| PostgreSQL isolation | PASS | Both `db.*.dev.test:5432` endpoints stored and returned their own project value |
| Redis isolation | PASS | Both `redis.*.dev.test:6379` endpoints stored and returned their own project value |
| Selective down | PASS | Stopping A removed only A's names and listeners; B continued serving HTTP, PostgreSQL, and Redis |
| Daemon restart recovery | PASS | Restarting `codock.service` restored B's HTTP and TCP data plane from persisted desired state; `doctor` returned `ok` |
| Installed uninstall | PASS | Uninstall removed aliases, hosts entries, helper binary, root service file, receipts, generated overrides, user service, and runtime directories; project source and Docker resources were preserved |
| Repeated uninstall | PASS | A second invocation without a daemon returned the persisted terminal result after validating private state and absent service artifacts |
| Ordinary Compose escape hatch | PASS | The unchanged B source started with plain `docker compose`; HTTP, PostgreSQL, and Redis worked on its original ports |

The run found and fixed five production-only issues: helper startup readiness, Linux user-service restart during upgrades, Compose distribution-version parsing, host-runtime activation after daemon restart, and diagnostics retaining removed endpoints.
The installed uninstall also exposed the missing no-daemon result path for a second invocation; the CLI now reads only a verified, immutable completed result.

This is not release-package evidence.
No Debian package was assembled, rootless Docker was not used, Docker itself was not restarted during an active operation, and no external peer tested LAN isolation.

## 2026-08-21 Dependency Security Validation

The source dependency graph initially exposed 29 reachable vulnerabilities across 13 modules.
Updating Caddy to 2.11.4 removed the affected Caddy, Smallstep, Nebula, QUIC, and `x/crypto` paths.
Codock then moved from the monolithic `github.com/docker/docker` module to `github.com/moby/moby/client` 0.5.1 and `github.com/moby/moby/api` 1.55.0.
The modular client excludes the Moby daemon and plugin code that Codock does not use.

Commands and outcomes:

```text
make vuln                                                       PASS, 0 reachable vulnerabilities
go test ./...                                                   PASS
go test -race ./...                                             PASS
go vet ./...                                                    PASS
sh -n scripts/install-development-macos.sh                      PASS
sh -n scripts/install-development-linux.sh                      PASS
```

`govulncheck` also reported two vulnerabilities in imported packages and two in required modules, but found no call path from Codock to those symbols.
This closes the reachable source-dependency finding only.
Release package signing, notarization, provenance, and artifact scanning remain open.

## 2026-08-21 Native Linux Docker Restart Run

The dedicated Ubuntu 24.04 arm64 `codock-linux` VM ran the gated Docker restart E2E against its native Docker Engine 29.1.3.
The restart command was `sudo systemctl restart docker`, and passwordless sudo was available only inside this disposable VM.

The first run passed in 27.046 seconds.
The required repeated run then passed 20 of 20 trials in 527.332 seconds.
Each trial started the four-service project, restarted the real Docker daemon, waited for Docker readiness, and verified HTTP, PostgreSQL, and Redis through the same stable endpoints within 30 seconds.
The full E2E suite passed afterward in 227.268 seconds, and no containers or Codock-labeled networks remained.

```text
CODOCK_E2E_DOCKER_RESTART_COMMAND='sudo systemctl restart docker' \
  go test -tags=e2e ./test/e2e \
  -run '^TestDockerRestartRestoresStableEndpointsWithinThirtySeconds$' \
  -count=20 -v -timeout=30m                                    PASS, 20/20, 527.332s

go test -tags=e2e ./test/e2e -count=1 -timeout=20m              PASS, 227.268s
```

Docker and Compose were real, but this E2E uses injected resolver and listener adapters.
It does not prove recovery through the installed helper, system service, or stable `127.80.x.y` listeners.

The VM then installed the current `source-development` binaries from a fresh user state.
Setup returned `ready`, `doctor` passed all 17 checks, and project A reached `ready` through the systemd user daemon, root helper, real hosts entries, port 80, and stable `127.80.x.y` TCP listeners.

The first manual loop recovered one restart and then hung because its client probes had no connection timeout.
After adding bounded probes, another attempt recovered two restarts before Ubuntu rejected the third start with `Result=start-limit-hit`; this VM limits `docker.service` to three starts per minute.
These attempts are harness failures, not passing recovery trials.

The final run reset the service failure state and left 20 seconds between trials to stay below the systemd start limit.
It passed 20 of 20 Docker restarts.
After Docker reported ready, the installed path recovered both HTTP endpoints, PostgreSQL `SELECT 1`, and Redis `PONG` in one to three seconds on every trial.
The Codock user service and root helper stayed active throughout.

Final `doctor` output was `ok` with all 17 checks passing.
Installed uninstall returned `removed`, preserved the project source and containers, and removed the helper, service, aliases, hosts entry, receipt, and generated override.
Plain `docker compose -p project-a down --remove-orphans` then removed the preserved containers and network.
Docker remained active, while Codock services, `127.80.x.y` addresses, managed names, and validation containers were absent.

## 2026-08-21 Compose 2.40 Compatibility Validation

The final Linux race run exposed two failures in the private Compose control path.
`TestComposeCapturedGraphCanonicalRuntime` consistently lost `ROOT_IMAGE` when Compose 2.40.3 read the root interpolation environment from a FIFO.
The older stream spike also rewrote FIFO payloads without waiting for the current reader to close and timed out with Compose waiting on control streams.

Codock now parses captured root interpolation files in memory with the official Compose dotenv parser and passes the resolved values only to the Compose process environment.
Implicit `.env` loading stays disabled, so a file created after capture cannot affect the operation.
Include, extends, service `env_file`, config, secret, and canonical model inputs still use private streams or process environment and create no Codock credential file.
The spike writer now waits for each reader to close before serving another read.

Validation results:

```text
go test -race -tags=integration ./test/integration \
  -run '^TestComposeCapturedGraphCanonicalRuntime$' -count=3       PASS, 3/3, 37.974s

go test -race -tags=integration ./test/integration \
  -run '^TestComposePrivateStreamsAndCanonicalLifecycleHandoff$'  PASS, 1.777s

go test -race -tags=integration ./test/integration -count=1       PASS, Linux, 61.032s
go test -race -tags=e2e ./test/e2e -count=1                       PASS, Linux, 230.154s
go test -race -tags=integration ./test/integration \
  -run '^Test(ComposeCapturedGraphCanonicalRuntime|ComposePrivateStreamsAndCanonicalLifecycleHandoff)$' \
  -count=1                                                        PASS, macOS, 17.732s
make vuln                                                         PASS, 0 reachable vulnerabilities
```

## 2026-08-22 Release Package Validation

The package builders produced macOS `.pkg` and Debian `.deb` candidates for `amd64` and `arm64`.
The macOS builds used the explicit `--unsigned` inspection mode because no Developer ID or App Store Connect credentials were available.
Both macOS payloads contained the app, command link, helper, and LaunchDaemon at their fixed release paths with the expected architecture, ownership, and modes.
Their checksums passed:

```text
b6504d06cdad70de7e104142dbd9148cb33599c28b48589225be28e7d4a32201  codock-0.1.0-darwin-arm64-unsigned.pkg
f3e581772072b960945688bf70f07b6ffda762fae750ff96776209fc0040da5b  codock-0.1.0-darwin-amd64-unsigned.pkg
```

Repeated macOS package builds were not byte-identical because `pkgbuild` and `productbuild` add package metadata that was not normalized.
No unsigned package was installed, and this evidence does not cover signing, notarization, stapling, Gatekeeper, or release-helper execution.

The Debian builder produced root-owned packages for both architectures.
Two consecutive arm64 builds were byte-identical:

```text
2be822b5fa61cd3e7a12dbe8d56d275fd48d396dcc4f18ec9a549245514b7ddb  codock_0.1.0_arm64.deb
634b12e375e33f799c9762c62baf4be95f9c1d41b8400801b021b2d5ae3309bd  codock_0.1.0_amd64.deb
```

Ubuntu 24.04 arm64 installed the arm64 package with `dpkg`.
Before setup, the package payload was root-owned, the helper and user daemon were inactive, `/var/lib/codock` was `0700`, and the package had not started an unenrolled helper.

The first lifecycle attempt exposed two release defects.
`codock setup` could not register the per-user service after package installation, so setup now installs that service after an initial failed daemon connection and retries the connection for up to 15 seconds.
The helper also retained its source-development mode because its linker variables were addressed by module path instead of `main`; the builders now target `main.*` and a contract test covers every build script.

A preserved completed-uninstall database then showed that setup elevation ran before the daemon rejected closed setup intake.
That partial attempt enrolled a helper without an accepted setup operation.
Setup preview now rejects closed intake before returning any elevation request.
The orphan contained only the two package service-artifact receipts, was archived, and was not counted as a passing lifecycle.

The clean package run passed:

```text
dpkg -i codock_0.1.0_arm64.deb                         PASS
codock setup                                            PASS, ready
codock setup                                            PASS, repeated
codock doctor --json                                    PASS, 17/17
codock up                                                PASS, project-a/main ready
HTTP project-a and API probes                           PASS
PostgreSQL SELECT 1 and Redis PONG                      PASS
codock uninstall                                        PASS, removed
dpkg -r codock; dpkg -P codock                          PASS
go test ./... -count=1                                  PASS
go test -race ./... -count=1                            PASS
go vet ./...                                            PASS
make vuln                                               PASS, 0 reachable vulnerabilities
actionlint .github/workflows/release.yml                 PASS
```

Codock uninstall removed its daemon, helper activation, resolver entries, listeners, and generated override while preserving the Compose containers and project source as specified.
Plain `docker compose -p project-a down` removed the preserved containers afterward.
Package removal deleted all payload paths and retained the root and user state directories.
The VM ended with Docker active, no Codock package, no Codock services, and no validation containers.

The release workflow now builds both package formats and fails closed on macOS unless signing and notarization credentials are present.
The workflow passed `actionlint`, but its credentialed macOS path has not executed.

## 2026-08-23 Package Hardening Validation

**Host**: macOS 26.5.2 arm64 with Docker 29.4.0

| Validation | Result | Evidence |
|---|---|---|
| macOS payload assembly | PASS | Unsigned architecture-specific `.pkg` files for `amd64` and `arm64` passed payload, license, uninstaller, architecture, and checksum inspection |
| Debian payload assembly | PASS | `amd64` and `arm64` packages passed `dpkg-deb` metadata and payload inspection in a clean Go 1.26 Debian builder |
| Signed APT metadata | PASS WITH EPHEMERAL KEY | `stable/main` indexes, by-hash files, `Valid-Until`, `InRelease`, and `Release.gpg` passed `gpgv` verification |
| APT install and removal | PASS IN ARM64 CONTAINERS | Ubuntu 24.04 and Debian 13 installed from the signed local repository, verified package paths and state, then removed and purged the package |
| Removal refusal | PASS | APT refused to remove an installed package while an enrollment receipt remained and succeeded after the synthetic receipt was removed |
| Hardened systemd lifecycle | PASS IN UBUNTU ARM64 CONTAINER | The package enrolled the helper, reconciled a regular `/etc/hosts`, validated the loopback route, survived an enrolled package reinstall, completed Codock uninstall, retained package-owned files until APT removal, then removed and purged cleanly |
| Go and workflow checks | PASS | Full tests, race tests, vet, shell syntax, YAML parsing, `actionlint`, and contract tests passed |

The systemd test used a privileged Ubuntu 24.04 container with systemd as PID 1.
Docker bind-mounts `/etc/hosts`, so the test unmounted that special file and restored it as a regular container file before reconciliation.
This proves the systemd sandbox and package lifecycle in that container; it is not physical-host or network-isolation evidence.
The APT signing key was generated only for this test.
No production key, signed macOS installer, notarization service, package upgrade from an earlier release, or hosted repository was exercised.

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

The Ubuntu arm64 VM also passed the complete helper-backed path with native Docker.
It used real `/etc/hosts` updates, Linux `127/8` addresses, port 80 descriptor transfer, canonical PostgreSQL and Redis listeners, daemon restart recovery, and receipt-verified uninstall.
The release `.deb` repeated setup, diagnostics, HTTP, PostgreSQL, Redis, Codock uninstall, and package removal on the same host.
The 20 Docker restart trials still apply only to the source-development profile.

Compose accepts the full control graph and canonical lifecycle model through named pipes.
Runtime configs work as canonical config `content`, and runtime secrets work as environment-backed Compose secrets.
OrbStack does not support config or secret FIFOs because it bind-mounts those sources instead of snapshotting them.

## Remaining Gates

- Repeat the same runtime scenarios with Docker Desktop on current and previous supported macOS releases.
- Run on the remaining supported Linux families and every rootless Docker configuration.
- Repeat macOS `/32` alias creation, reconciliation, and removal through the signed release helper.
- Validate low-port listener descriptor passing for HTTP port 80 and TCP ports below 1024.
- Repeat the private control graph, config-content, and environment-backed-secret test on every supported Compose release target.
- Repeat the helper-provisioned TCP proxy and stable `127.80.x.y` address path on the remaining release targets.
- Repeat PostgreSQL and Redis same-port isolation through those helper-provisioned addresses on the remaining release targets.
- Repeat the Caddy gateway through the helper-provided `127.0.0.1:80` listener on the signed macOS package and remaining Linux targets.
- Validate LAN isolation from a separate physical or network-namespace peer; same-host LAN-address refusal is useful but not sufficient release evidence.
- Repeat the recovery counts through the installed helper on every release target, including Docker daemon restart.
- Run the macOS package workflow with real Developer ID and App Store Connect credentials, then install and remove the signed and notarized packages on every selected macOS row.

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
