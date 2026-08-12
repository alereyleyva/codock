---

description: "Implementation tasks for Codock local orchestration"
---

# Tasks: Codock Local Orchestration

**Input**: Design documents from `/specs/001-codock-local-orchestration/`

**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/`, and `quickstart.md`

**Tests**: The specification requires TDD, contract tests, fuzz tests, real Docker integration tests, end-to-end tests, race detection, and dedicated macOS and Linux validation. In each story, write the listed tests first and confirm they fail before implementation.

**Organization**: Tasks are grouped by user story. Each story ends with an independently runnable acceptance path.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel because it changes different files and has no dependency on another incomplete task in the phase
- **[Story]**: Maps the task to a user story in `spec.md`
- Every task names the file or directory it changes

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Initialize the Go project, build entry points, test commands, fixtures, and release automation.

- [X] T001 Initialize the Go 1.26 module and pin Caddy, modernc SQLite, YAML v3, and Docker Engine dependencies in go.mod and go.sum
- [ ] T002 [P] Add build, unit, race, integration, E2E, fuzz, vulnerability, and clean targets in Makefile
- [X] T003 [P] Create public CLI and host-helper composition roots in cmd/codock/main.go and cmd/codock-host-helper/main.go
- [X] T004 [P] Create package skeletons with package documentation in internal/app/doc.go, internal/cli/doc.go, internal/daemon/doc.go, internal/domain/doc.go, internal/manifest/doc.go, internal/compose/doc.go, internal/docker/doc.go, internal/state/doc.go, internal/reconcile/doc.go, internal/endpoint/doc.go, internal/allocator/doc.go, internal/proxy/http/doc.go, internal/proxy/tcp/doc.go, internal/resolver/doc.go, internal/hosthelper/doc.go, internal/diagnostics/doc.go, internal/platform/doc.go, and internal/logging/doc.go
- [ ] T005 [P] Publish the v1 manifest schema at schema/codock-v1.schema.json from specs/001-codock-local-orchestration/contracts/codock.schema.json
- [ ] T006 [P] Add reusable process, socket, temporary-project, Docker, and capability-gate helpers in test/support/process.go, test/support/socket.go, test/support/project.go, test/support/docker.go, and test/support/capabilities.go
- [ ] T007 [P] Configure formatting, vet, unit, race, and vulnerability checks in .github/workflows/ci.yml
- [ ] T008 [P] Configure darwin/amd64, darwin/arm64, linux/amd64, and linux/arm64 release builds in .github/workflows/release.yml
- [X] T009 [P] Add deterministic version, protocol, and build metadata in internal/app/version.go and internal/app/version_test.go
- [ ] T010 [P] Create the platform-spike evidence table and release-matrix fields in specs/001-codock-local-orchestration/runtime-validation.md

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Implement private paths, durable state, typed errors, protocol negotiation, and the daemon boundary used by every story.

**Critical**: No user story work starts until this phase passes unit, contract, and race tests.

### Tests

- [ ] T011 [P] Write table-driven domain state-transition and invariant tests in internal/domain/model_test.go
- [ ] T012 [P] Write migration, constraint, transaction-boundary, and crash-reopen tests for every data-model entity in internal/state/migrations_test.go and internal/state/store_test.go
- [ ] T013 [P] Write private path, mode, umask, symlink, and singleton-lock tests for macOS and Linux in internal/platform/paths_test.go and internal/daemon/lock_test.go
- [ ] T014 [P] Write daemon handshake, strict JSON, request-limit, timeout, socket-mode, and incompatible-protocol contract tests in test/contract/daemon_handshake_test.go

### Implementation

- [ ] T015 [P] Implement installation, project, environment, service, endpoint, allocation, operation, resource, volume, artifact, receipt, and tombstone domain types in internal/domain/model.go
- [ ] T016 [P] Implement typed public problems, error codes, remediation fields, and credential-safe wrapping in internal/domain/problem.go
- [ ] T017 [P] Implement local structured logging, sensitive-field rejection, and message redaction in internal/logging/logger.go and internal/logging/redact.go
- [ ] T018 Implement the complete initial SQLite schema, indexes, constraints, and triggers in internal/state/migrations/0001_initial.sql and internal/state/migrations.go
- [ ] T019 Implement SQLite startup with foreign keys, WAL, synchronous FULL, busy timeout, transactional migrations, and single-daemon ownership in internal/state/database.go
- [ ] T020 Implement transactional repositories for all foundational entities in internal/state/store.go, internal/state/projects.go, internal/state/environments.go, internal/state/endpoints.go, internal/state/operations.go, and internal/state/resources.go
- [ ] T021 [P] Implement secure XDG and macOS config, state, runtime, generated-artifact, and socket paths in internal/platform/paths.go, internal/platform/darwin/paths.go, and internal/platform/linux/paths.go
- [ ] T022 Implement private-directory creation, `umask 077`, socket cleanup, and process singleton locking in internal/daemon/runtime.go and internal/daemon/lock.go
- [ ] T023 [P] Implement strict versioned daemon request, response, operation, endpoint, diagnostic, and error DTOs in internal/daemon/protocol.go
- [ ] T024 Implement the HTTP/1.1 Unix-socket server, peer checks, handshake, body limits, timeouts, and error envelopes in internal/daemon/server.go and internal/daemon/peer_darwin.go and internal/daemon/peer_linux.go
- [ ] T025 Implement the negotiated Unix-socket daemon client and safe socket discovery in internal/daemon/client.go
- [ ] T026 Wire foreground daemon mode, startup migrations, local logging, shutdown, and protocol serving in internal/app/daemon.go and internal/cli/daemon.go

**Checkpoint**: `go test -race ./internal/domain ./internal/state ./internal/platform/... ./internal/daemon ./test/contract` passes without Docker or elevation.

---

## Phase 3: User Story 1 - Run Projects Without Port Conflicts (Priority: P1) MVP

**Goal**: Start two unrelated Compose projects with identical fixed ports and expose isolated HTTP, PostgreSQL, and Redis endpoints through stable names without changing source files.

**Independent Test**: Start the two conflicting-port fixtures, access all eight endpoints with real clients, verify project isolation and streaming, confirm loopback-only publications, and compare source checksums before and after.

### Validation Spikes and Tests

- [ ] T027 [P] [US1] Build and run the Compose `!override`, profiles, multiple-file, fixed-port, and loopback-ephemeral publication spike in test/integration/compose_override_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T028 [P] [US1] Build and run the private-stream control-graph and canonical lifecycle handoff spike for include, extends, interpolation, configs, secrets, env files, and runtime paths in test/integration/compose_stream_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T029 [P] [US1] Build and run Docker Desktop, native Linux, and rootless Docker loopback publication and rediscovery spikes in test/integration/docker_publication_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T030 [P] [US1] Build and run arbitrary Linux 127/8 bind and macOS lo0 /32 alias spikes in test/integration/loopback_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T031 [P] [US1] Build and run Caddy host routing, response streaming, request streaming, SSE, WebSocket, large-upload, and live-route replacement spikes in test/integration/http_gateway_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T032 [P] [US1] Build and run TCP half-close, PostgreSQL, and Redis forwarding spikes in test/integration/tcp_proxy_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T033 [P] [US1] Write YAML and JSON Schema parity contract tests for valid, unknown-field, duplicate-key, slug, port, kind, and compose-file fixtures in test/contract/manifest_test.go
- [ ] T034 [P] [US1] Write manifest parser fuzz tests for malformed, oversized, control-character, alias, duplicate-key, and hostile scalar inputs in internal/manifest/fuzz_test.go
- [ ] T035 [P] [US1] Write nearest-ancestor discovery and project-root confinement tests in internal/manifest/discovery_test.go and internal/compose/control_graph_test.go
- [ ] T036 [P] [US1] Write golden tests for canonical Compose capture, `!override` output, ownership labels, preserved settings, and rejected wildcard publications in internal/compose/override_test.go and test/contract/compose_test.go
- [ ] T037 [P] [US1] Write deterministic hostname, canonical-port, collision, and persistent allocation tests in internal/endpoint/naming_test.go and internal/allocator/allocator_test.go
- [ ] T038 [P] [US1] Write typed hosts, alias, listener-acquisition, descriptor-passing, generation, and peer-authorization contract tests in test/contract/host_helper_test.go
- [ ] T039 [P] [US1] Write real Caddy gateway integration tests for exact-host routing and long-lived HTTP traffic in test/integration/http_gateway_test.go
- [ ] T040 [P] [US1] Write real PostgreSQL and Redis same-port isolation tests plus synthetic half-close tests in test/integration/tcp_proxy_test.go
- [ ] T041 [P] [US1] Write the two-project, eight-endpoint, source-checksum, standard-inspection, and no-internal-port E2E test in test/e2e/multi_project_test.go
- [ ] T042 [P] [US1] Write external-peer LAN isolation tests for HTTP, PostgreSQL, and Redis in test/e2e/local_only_test.go

### Implementation

- [ ] T043 [P] [US1] Implement nearest-ancestor `codock.yaml` discovery and canonical project identity in internal/manifest/discovery.go
- [ ] T044 [P] [US1] Implement strict typed YAML decoding, duplicate-key detection, schema-equivalent validation, and endpoint defaults in internal/manifest/loader.go and internal/manifest/validate.go
- [ ] T045 [US1] Implement descriptor-relative no-follow capture of Compose files, includes, extends files, and interpolation env files beneath the project root in internal/compose/control_graph.go and internal/compose/open_beneath_darwin.go and internal/compose/open_beneath_linux.go
- [ ] T046 [US1] Implement private streaming namespaces, sensitive pipe endpoints, source digest rechecks, memory cleanup, and canonical Compose JSON capture in internal/compose/stream.go and internal/compose/config.go
- [ ] T047 [US1] Implement effective Compose semantic validation for services, ports, host networking, container names, volume names, named networks, external networks, and local contexts in internal/compose/validate.go
- [ ] T048 [US1] Implement complete `!override` port replacement, ownership labels, volume labels, and generated-artifact recording in internal/compose/override.go
- [ ] T049 [US1] Implement canonical-model Compose up execution with explicit project name, profiles, captured stdout/stderr, and no shell expansion in internal/compose/lifecycle.go
- [ ] T050 [P] [US1] Implement Docker context/version validation, container and volume inspection, event subscription, label verification, and ephemeral binding discovery in internal/docker/client.go and internal/docker/events.go
- [ ] T051 [P] [US1] Implement v1 hostname and stable address formatting rules in internal/endpoint/naming.go and internal/endpoint/format.go
- [ ] T052 [US1] Implement hash-first persisted loopback allocation, reserved-address filtering, probes, conflict detection, and stable retention in internal/allocator/allocator.go
- [ ] T053 [P] [US1] Implement the strict host-helper runtime server, peer authorization, generation checks, and receipt store in internal/hosthelper/server.go and internal/hosthelper/receipts.go
- [ ] T054 [US1] Implement atomic receipt-backed hosts-block reconciliation in internal/hosthelper/hosts.go and internal/hosthelper/hosts_darwin.go and internal/hosthelper/hosts_linux.go
- [ ] T055 [US1] Implement macOS alias reconciliation, Linux loopback verification, approved listener binding, and descriptor transfer in internal/hosthelper/loopback_darwin.go, internal/hosthelper/loopback_linux.go, internal/hosthelper/listener.go, internal/hosthelper/fd_darwin.go, and internal/hosthelper/fd_linux.go
- [ ] T056 [US1] Implement the typed unprivileged helper client and desired-set resolver reconciliation in internal/hosthelper/client.go and internal/resolver/resolver.go
- [ ] T057 [P] [US1] Implement streaming TCP listener lifecycle, bidirectional copy, half-close, cancellation, and dynamic upstream replacement in internal/proxy/tcp/proxy.go and internal/proxy/tcp/manager.go
- [ ] T058 [P] [US1] Implement embedded Caddy startup, exact-host route reconciliation, disabled automatic HTTPS, private admin socket, and no Docker access in internal/proxy/http/gateway.go and internal/proxy/http/routes.go
- [ ] T059 [US1] Implement project, service, endpoint, allocation, artifact, resource, and volume-claim persistence for an accepted up generation in internal/state/up.go
- [ ] T060 [US1] Implement observe-before-act up reconciliation across Compose, Docker, aliases, resolver, HTTP routes, TCP listeners, reachability, and final status in internal/reconcile/up.go
- [ ] T061 [US1] Implement `POST /v1/environments/up` submission, polling, idempotency, and result mapping in internal/daemon/environments.go and internal/daemon/operations.go
- [ ] T062 [US1] Implement `codock up`, project discovery, human and JSON output, progress separation, and ready/degraded/failed exits in internal/cli/up.go and internal/cli/render.go
- [ ] T063 [P] [US1] Create conflicting-port HTTP, PostgreSQL, and Redis fixture projects in test/fixtures/conflicting-ports/project-a and test/fixtures/conflicting-ports/project-b
- [ ] T064 [US1] Run the full US1 contract, integration, E2E, race, and source-checksum suite and record supported-host evidence in specs/001-codock-local-orchestration/runtime-validation.md

**Checkpoint**: User Story 1 passes independently on one supported macOS host and one supported Linux host with all eight endpoints isolated and source files unchanged.

---

## Phase 4: User Story 2 - Run Parallel Project Environments (Priority: P2)

**Goal**: Run `main` and explicitly named environments of one project with separate names, Compose resources, data, and concurrent operation queues.

**Independent Test**: Start `main` and `feature-auth`, write different PostgreSQL and Redis values, verify distinct endpoints and Docker resources, run unrelated mutations concurrently, and verify same-environment FIFO ordering.

### Tests

- [ ] T065 [P] [US2] Write environment-name precedence, default-main, slug, hostname, and Compose-project-name tests in internal/domain/identity_test.go and internal/endpoint/naming_environment_test.go
- [ ] T066 [P] [US2] Write durable generation reservation, request idempotency, FIFO, and one-running-operation constraint tests in internal/state/operation_queue_test.go
- [ ] T067 [P] [US2] Write worker tests proving unrelated environments run concurrently and same-environment mutations run in accepted order in internal/reconcile/workers_test.go
- [ ] T068 [P] [US2] Write project-root, logical-identity, Compose-name, and hostname collision tests in test/integration/environment_conflict_test.go
- [ ] T069 [P] [US2] Write daemon API contract tests for explicit environments, generation envelopes, duplicate request IDs, and exact targeting in test/contract/daemon_environments_test.go
- [ ] T070 [P] [US2] Write the main/feature-auth endpoint, network, container, volume, data-isolation, and concurrency E2E test in test/e2e/multi_environment_test.go

### Implementation

- [ ] T071 [P] [US2] Implement default and explicit environment identity plus deterministic collision-resistant Compose project naming in internal/domain/identity.go
- [ ] T072 [US2] Enforce retained logical identity, Compose project name, and endpoint hostname uniqueness with conflict-location reporting in internal/state/identities.go
- [ ] T073 [US2] Implement transactional generation reservation, semantic request fingerprints, idempotent request lookup, and FIFO queue selection in internal/state/operation_queue.go
- [ ] T074 [US2] Implement bounded global concurrency and one durable FIFO worker per environment in internal/reconcile/workers.go
- [ ] T075 [US2] Resume running operations and queued generations in order during daemon startup in internal/reconcile/resume.go
- [ ] T076 [US2] Propagate explicit environment selection through manifest requests, Compose project names, endpoint derivation, and up reconciliation in internal/reconcile/environment.go
- [ ] T077 [US2] Add `--env` parsing, defaulting, validation, and targeting to up, down, and endpoint command definitions in internal/cli/commands.go
- [ ] T078 [P] [US2] Create same-project main and feature-auth fixtures with isolated database and cache data in test/fixtures/multi-environment/main and test/fixtures/multi-environment/feature-auth
- [ ] T079 [US2] Run the US2 unit, contract, integration, E2E, and race suites for 20 repeated environments and record collision and concurrency evidence in specs/001-codock-local-orchestration/runtime-validation.md

**Checkpoint**: `main` and `feature-auth` run together, use canonical ports, preserve separate data, and accept unrelated operations concurrently.

---

## Phase 5: User Story 3 - Use Stable Endpoints With Normal Tools (Priority: P3)

**Goal**: List and filter environments and retrieve stable endpoint values in address, URL, JSON, and environment-variable formats without exposing credentials or internal bindings.

**Independent Test**: Start one environment, inspect it with `codock ps` and `codock endpoint`, parse machine output, and connect with `curl`, `psql`, and `redis-cli` using only reported values.

### Tests

- [ ] T080 [P] [US3] Write CLI golden and exit-code contract tests for `ps` human/JSON output and exact project/environment filters in test/contract/cli_ps_test.go
- [ ] T081 [P] [US3] Write CLI golden tests for endpoint address, URL, JSON, env, HTTP port 80, missing scheme, and credential omission in test/contract/cli_endpoint_test.go
- [ ] T082 [P] [US3] Write daemon list-environments and get-endpoint API contract tests that reject internal binding fields in test/contract/daemon_query_test.go
- [ ] T083 [P] [US3] Write stdout/stderr separation and one-JSON-value process tests in test/integration/machine_output_test.go
- [ ] T084 [P] [US3] Write a standard-client endpoint-discovery E2E test using curl, psql, and redis-cli in test/e2e/normal_tools_test.go

### Implementation

- [ ] T085 [P] [US3] Implement read models that join environments, services, and endpoints without secret or internal-binding fields in internal/state/queries.go
- [ ] T086 [US3] Implement exact project/environment filtering on `GET /v1/environments` in internal/daemon/query.go
- [ ] T087 [US3] Implement stable-only `GET /v1/environments/{environment_id}/endpoints/{endpoint_name}` responses in internal/daemon/query.go
- [ ] T088 [P] [US3] Implement deterministic table and structured environment rendering in internal/cli/render_ps.go
- [ ] T089 [P] [US3] Implement address, URL, JSON, and env endpoint rendering with scheme validation and safe variable names in internal/cli/render_endpoint.go
- [ ] T090 [US3] Implement `codock ps` filters, daemon query, JSON selection, and exits in internal/cli/ps.go
- [ ] T091 [US3] Implement `codock endpoint <name>` environment selection, format parsing, daemon query, and errors in internal/cli/endpoint.go
- [ ] T092 [US3] Run the US3 contract and E2E suites and record standard-client and no-credential evidence in specs/001-codock-local-orchestration/runtime-validation.md

**Checkpoint**: All reported values work in standard clients, filters are exact, machine output parses cleanly, and no internal port or credential appears.

---

## Phase 6: User Story 4 - Preserve Environments Through Lifecycle Changes (Priority: P4)

**Goal**: Preserve stable endpoints and data across down/up cycles, service recreation, daemon or Docker restarts, interruptions, moved projects, and explicit safe volume deletion.

**Independent Test**: Record endpoints and data, recreate services and restart Codock and Docker, verify recovery within 30 seconds, preserve data on normal down, delete only selected owned volumes, and repeat interrupted down/forget operations safely.

### Tests

- [ ] T093 [P] [US4] Write down, delete-volumes, ownership-token, ambiguous-volume, bind-mount, and external-volume state tests in internal/state/down_test.go and internal/state/volumes_test.go
- [ ] T094 [P] [US4] Write Compose down and source-less labeled Docker cleanup integration tests in test/integration/down_test.go
- [ ] T095 [P] [US4] Write service recreation and Docker event rediscovery integration tests in test/integration/recreation_test.go
- [ ] T096 [P] [US4] Write daemon, Docker, and container restart recovery tests with stable allocations and a 30-second bound in test/e2e/recovery_test.go
- [ ] T097 [P] [US4] Write crash-window tests after every up/down external phase and ownership recheck in test/e2e/interrupted_operations_test.go
- [ ] T098 [P] [US4] Write 20-trial owned-volume deletion and ambiguous-data preservation tests in test/e2e/volume_safety_test.go
- [ ] T099 [P] [US4] Write moved/deleted project, `--project`, `--forget`, tombstone idempotency, and source-less no-volume-delete tests in test/e2e/moved_project_test.go
- [ ] T100 [P] [US4] Write cross-environment shutdown isolation tests in test/e2e/down_isolation_test.go

### Implementation

- [ ] T101 [P] [US4] Implement precommitted random volume claims, generated ownership labels, post-up classification, and deletion eligibility in internal/state/volumes.go
- [ ] T102 [US4] Implement ownership-verified Compose down, endpoint withdrawal, allocation retention, and preserved-volume results in internal/reconcile/down.go
- [ ] T103 [US4] Implement `--volumes` deletion using durable claims plus current Docker, Compose, installation, environment, and token labels in internal/reconcile/volumes.go
- [ ] T104 [P] [US4] Implement Docker event coalescing, service recreation observation, and upstream rebinding in internal/reconcile/events.go
- [ ] T105 [US4] Implement startup observation and restoration of routes, aliases, resolver records, listeners, and endpoint statuses in internal/reconcile/recovery.go
- [ ] T106 [US4] Implement bounded retries, next-attempt persistence, independently verified blocker handling, and 30-second recovery tracking in internal/reconcile/retry.go
- [ ] T107 [US4] Persist external phase progress and observe-before-retry checkpoints for crash-safe up and down in internal/state/checkpoints.go and internal/reconcile/checkpoints.go
- [ ] T108 [US4] Implement source-less container/network cleanup with exact ownership labels and refusal on ambiguity in internal/docker/recovery.go
- [ ] T109 [US4] Implement retained-identity release, allocation release, generated-artifact cleanup, and bounded tombstones in internal/state/forget.go and internal/reconcile/forget.go
- [ ] T110 [US4] Implement daemon down submission for discovered roots and unique tracked project selection, including delete and forget semantics, in internal/daemon/environments.go
- [ ] T111 [US4] Implement `codock down`, `--project`, `--env`, `--volumes`, `--forget`, human/JSON results, and partial-removal exits in internal/cli/down.go
- [ ] T112 [US4] Run 20 recovery, interruption, and volume-safety trials on each available release host and record timing and ownership evidence in specs/001-codock-local-orchestration/runtime-validation.md

**Checkpoint**: Endpoint identities survive lifecycle changes, normal down preserves data, explicit deletion removes only proven owned volumes, and interrupted operations converge.

---

## Phase 7: User Story 5 - Diagnose Blocked or Degraded Environments (Priority: P5)

**Goal**: Report exact validation, Docker, resolver, route, listener, and partial-start failures with impact and remediation through operation results and `codock doctor`.

**Independent Test**: Inject every specified failure class, verify ready/degraded/failed classification, and confirm doctor names the affected capability, impact, and next action without claiming unverified VPN causes.

### Tests

- [ ] T113 [P] [US5] Write semantic Compose error tests for missing services, close-match suggestions, target ports, unsafe publications, global names, and unsupported networks in test/contract/validation_errors_test.go
- [ ] T114 [P] [US5] Write environment ready/degraded/failed aggregation and partial-endpoint result tests in internal/domain/status_test.go and internal/reconcile/status_test.go
- [ ] T115 [P] [US5] Write diagnostic check contract tests for ordered ok, warning, and failed results with impact and remediation in test/contract/daemon_doctor_test.go
- [ ] T116 [P] [US5] Write CLI golden and stdout/stderr tests for human and JSON doctor output in test/contract/cli_doctor_test.go
- [ ] T117 [P] [US5] Write injected Docker, Compose, daemon, helper, resolver, port, route, endpoint, retained-root, VPN, and rootless capability integration tests in test/integration/doctor_test.go
- [ ] T118 [P] [US5] Write the five scripted first-user failure scenarios from SC-008 in test/e2e/diagnostics_test.go

### Implementation

- [ ] T119 [P] [US5] Implement close-match suggestions and field/resource-specific corrective problems in internal/manifest/problems.go and internal/compose/problems.go
- [ ] T120 [US5] Implement service, endpoint, and environment status aggregation using the release ready/degraded/failed definitions in internal/reconcile/status.go
- [ ] T121 [P] [US5] Implement diagnostic check types, ordering, timing, warning confidence, and aggregate status in internal/diagnostics/model.go and internal/diagnostics/runner.go
- [ ] T122 [P] [US5] Implement platform, architecture, Docker Engine, Compose, local-context, and rootless checks in internal/diagnostics/docker.go and internal/diagnostics/platform.go
- [ ] T123 [P] [US5] Implement daemon protocol, private permission, helper, loopback, port 80, resolver, gateway, TCP, retained-root, and endpoint checks in internal/diagnostics/codock.go and internal/diagnostics/network.go
- [ ] T124 [US5] Implement `POST /v1/doctor` and safe diagnostic serialization in internal/daemon/doctor.go
- [ ] T125 [US5] Implement `codock doctor`, human/JSON rendering, warning semantics, and exit codes in internal/cli/doctor.go and internal/cli/render_doctor.go
- [ ] T126 [US5] Integrate actionable problems into up, down, recovery, ps, and endpoint responses in internal/daemon/problems.go and internal/cli/problems.go
- [ ] T127 [US5] Run all scripted diagnostic failures and record exact resource, impact, remediation, and warning behavior in specs/001-codock-local-orchestration/runtime-validation.md

**Checkpoint**: Every confirmed failure is actionable, partial success is never reported as ready, and unverified VPN or restricted-Docker causes remain warnings.

---

## Phase 8: User Story 6 - Adopt Codock Without Surrendering Project Control (Priority: P6)

**Goal**: Provide idempotent setup and uninstall, trusted helper enrollment, private unprivileged daily operation, ordinary Docker visibility, offline operation, credential safety, and receipt-verified reversal.

**Independent Test**: Set up a clean supported host, run and remove a project, repeat interrupted setup and uninstall, test another local account and hostile manifests, disconnect networking, and verify unchanged source, local-only services, preserved data, ordinary Compose recovery, and removal of only owned host changes.

### Validation Spikes and Tests

- [ ] T128 [P] [US6] Build and run package-trust, administrator-enrollment, peer-authentication, descriptor-passing, hosts transaction, interrupted setup, and uninstall spikes in test/integration/host_helper_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T129 [P] [US6] Build and run external-peer LAN, VPN-warning, restricted-Docker, and offline-operation spikes in test/integration/security_spike_test.go and record results in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T130 [P] [US6] Write helper enrollment, installed-artifact trust, authorized UID, CIDR replacement refusal, and bootstrap argument contract tests in test/contract/host_helper_enroll_test.go
- [ ] T131 [P] [US6] Write setup and uninstall CLI/daemon contract tests for idempotency, maintenance ordering, mutation-intake closure, residual conflicts, and JSON output in test/contract/setup_uninstall_test.go
- [ ] T132 [P] [US6] Write cross-account daemon socket, state file, helper API, receipt, and generated-artifact permission tests in test/integration/local_user_security_test.go
- [ ] T133 [P] [US6] Write hostile manifest path, shell metacharacter, option injection, symlink swap, oversized input, and control-character tests in test/integration/project_input_security_test.go
- [ ] T134 [P] [US6] Write credential canary tests across Compose capture, state, artifacts, output, diagnostics, and logs in test/integration/credential_safety_test.go
- [ ] T135 [P] [US6] Write no-Docker-socket-injection, standard Docker inspection, offline operation, and no-telemetry tests in test/e2e/adoption_security_test.go
- [ ] T136 [P] [US6] Write repeated setup, interrupted uninstall, modified-host-artifact, data preservation, ordinary Compose, and non-default `-p` escape-hatch E2E tests in test/e2e/uninstall_test.go

### Implementation

- [ ] T137 [P] [US6] Implement helper installed-file ownership, mode, symlink, signer/package-record, protocol, and installation-identity verification in internal/hosthelper/trust_darwin.go and internal/hosthelper/trust_linux.go
- [ ] T138 [US6] Implement the fixed administrator enrollment command with displayed authority, local UID validation, approved 127/8 CIDR validation, atomic root receipt creation, and replacement refusal in internal/hosthelper/enroll.go and cmd/codock-host-helper/main.go
- [ ] T139 [P] [US6] Implement LaunchAgent, systemd user-service, and foreground fallback registration in internal/platform/darwin/service.go and internal/platform/linux/service.go
- [ ] T140 [US6] Implement durable installation-wide setup and uninstall queues, environment-queue drain, maintenance locking, and atomic mutation-intake closure in internal/state/maintenance.go and internal/reconcile/maintenance.go
- [ ] T141 [US6] Implement setup capability verification, private path initialization, trusted helper activation, explicit change preview, enrollment, service registration, and shared-resource reconciliation in internal/reconcile/setup.go
- [ ] T142 [US6] Implement receipt-verified helper uninstall for hosts blocks, aliases, listeners, service artifacts, partial progress, conflicts, and receipt-last removal in internal/hosthelper/uninstall.go
- [ ] T143 [US6] Implement user-service shutdown, runtime cleanup, generated-artifact cleanup, preserved project data, helper uninstall, residual reporting, and resumable uninstall in internal/reconcile/uninstall.go
- [ ] T144 [US6] Implement daemon setup and uninstall submission, idempotent retry attachment, maintenance status polling, and closed-intake errors in internal/daemon/maintenance.go
- [ ] T145 [US6] Implement `codock setup` with change preview, explicit elevation boundary, human/JSON results, and resumable behavior in internal/cli/setup.go
- [ ] T146 [US6] Implement `codock uninstall` with human/JSON results, residual manual actions, preserved-data reporting, and resumable behavior in internal/cli/uninstall.go
- [ ] T147 [P] [US6] Add macOS installer service definitions and Linux system package service definitions in packaging/macos/codock-host-helper.plist, packaging/macos/distribution.xml, packaging/linux/codock-host-helper.service, and packaging/linux/tmpfiles.conf
- [ ] T148 [US6] Run setup, security, offline, uninstall, and ordinary-Compose escape-hatch suites on each release target and record evidence in specs/001-codock-local-orchestration/runtime-validation.md

**Checkpoint**: Setup and uninstall are repeatable, daily commands are unprivileged, other users are denied, no credential or telemetry escapes, and ordinary Compose remains usable from unchanged project files.

---

## Phase 9: Polish and Cross-Cutting Concerns

**Purpose**: Validate release performance, portability, security, documentation, and complete acceptance coverage after all selected stories pass.

- [ ] T149 [P] Add 10-environment and 100-endpoint performance fixtures and benchmarks for ps, endpoint, and doctor in test/performance/commands_test.go
- [ ] T150 Optimize measured state queries, daemon serialization, and diagnostic scheduling to meet SC-007 in internal/state/queries.go, internal/daemon/query.go, and internal/diagnostics/runner.go
- [ ] T151 [P] Add full-suite fuzz, race, and vulnerability CI jobs with retained failure artifacts in .github/workflows/ci.yml
- [ ] T152 [P] Add the exact supported OS, architecture, Docker, Compose, and package validation matrix in docs/release-support.md
- [ ] T153 [P] Write installation, first-project, command, security, data-safety, troubleshooting, and uninstall documentation in docs/install.md, docs/getting-started.md, docs/commands.md, docs/security.md, and docs/troubleshooting.md
- [ ] T154 Run every command and scenario in specs/001-codock-local-orchestration/quickstart.md and record pass/fail evidence in specs/001-codock-local-orchestration/runtime-validation.md
- [ ] T155 Execute SC-006, SC-008, and SC-012 participant protocols and record anonymized timing, diagnostic, task-order, and preference results in specs/001-codock-local-orchestration/usability-validation.md
- [ ] T156 Complete the release acceptance checklist for SC-001 through SC-012 and link every result to test or host evidence in specs/001-codock-local-orchestration/release-acceptance.md

---

## Dependencies and Execution Order

### Phase Dependencies

| Phase | Depends on | Completion gate |
|---|---|---|
| Phase 1: Setup | None | Module, commands, test harness, and CI exist |
| Phase 2: Foundational | Phase 1 | Private daemon and SQLite foundation pass race and contract tests |
| Phase 3: US1 | Phase 2 | Core validation spikes pass; two conflicting projects pass E2E |
| Phase 4: US2 | Phase 3 | Parallel environments and FIFO/concurrent queues pass E2E |
| Phase 5: US3 | Phase 3 | Stable-only query and output contracts pass with standard clients |
| Phase 6: US4 | Phase 3; US2 required for cross-environment shutdown scenario | Recovery, interruption, down, volume, and forget tests pass |
| Phase 7: US5 | Phase 3; Phase 5 for final output integration | Failure injection and doctor contracts pass |
| Phase 8: US6 | Phases 3, 4, and 7 | Setup, security, uninstall, and escape-hatch tests pass |
| Phase 9: Polish | All selected story phases | Quickstart and SC-001 through SC-012 evidence complete |

### User Story Completion Graph

```text
Setup -> Foundational -> US1
                         |-> US2 -> US4 -|
                         |-> US3 -> US5 -|-> US6 -> Polish
                         |-----------> US4
```

US2 and US3 can proceed in parallel after US1.
US4 can begin its single-environment recovery work after US1 while its cross-environment scenario waits for US2.
US5 diagnostic internals can begin after US1 while final CLI integration waits for US3.

### Within Each User Story

1. Add the listed tests and confirm the relevant tests fail.
2. Complete required runtime spikes before production code that depends on them.
3. Implement domain and persistence changes before orchestration.
4. Implement adapters before reconciliation and daemon routes.
5. Implement CLI behavior after daemon contracts.
6. Run the independent E2E test and update runtime evidence before declaring the story complete.

---

## Parallel Execution Examples

### User Story 1

```text
Parallel spike group: T027, T028, T029, T030, T031, T032
Parallel contract/unit group: T033, T034, T035, T036, T037, T038
Parallel data-plane integration group: T039, T040, T041, T042
Parallel implementation group after prerequisites: T050, T051, T053, T057, T058
```

### User Story 2

```text
Parallel test group: T065, T066, T067, T068, T069, T070
Parallel implementation group after queue foundations: T071, T078
```

### User Story 3

```text
Parallel test group: T080, T081, T082, T083, T084
Parallel implementation group after query models: T088, T089
```

### User Story 4

```text
Parallel test group: T093, T094, T095, T096, T097, T098, T099, T100
Parallel implementation group after down state exists: T104 and single-environment portions of T105
```

### User Story 5

```text
Parallel test group: T113, T114, T115, T116, T117, T118
Parallel implementation group after the diagnostic model: T122, T123
```

### User Story 6

```text
Parallel spike and test group: T128, T129, T130, T131, T132, T133, T134, T135, T136
Parallel platform implementation group after trust contracts: T137, T139, T147
```

---

## Implementation Strategy

### MVP First: User Story 1

1. Complete Setup and Foundational phases.
2. Run US1 validation spikes and stop if any supported-platform assumption fails.
3. Complete US1 tests and implementation.
4. Validate two conflicting projects independently on macOS and Linux.
5. Treat this as the MVP: stable HTTP, PostgreSQL, and Redis names for multiple projects.

### Incremental Delivery

1. Add US2 for worktrees and concurrent environments.
2. Add US3 for discoverable, scriptable endpoints.
3. Add US4 for safe daily lifecycle and recovery.
4. Add US5 for actionable failure diagnosis.
5. Add US6 for supported setup, security, reversibility, and release packaging.
6. Complete cross-cutting performance, platform, usability, and release evidence.

### Commit Strategy

Commit each task or coherent test-plus-implementation slice as an atomic Conventional Commit.
Do not combine unrelated story work in one commit.

## Notes

- A failed validation spike blocks dependent implementation and requires an update to the plan, specification, or relevant ADR.
- Real Docker and platform tests must not count as passing when skipped because prerequisites are missing.
- Every destructive path requires durable ownership evidence plus matching current provider labels or root-owned receipts.
- Never persist Compose source, `.env` content, interpolated models, subprocess output containing credentials, or endpoint credentials.
