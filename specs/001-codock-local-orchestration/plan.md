# Implementation Plan: Codock Local Orchestration

**Branch**: `001-codock-local-orchestration` | **Date**: 2026-08-12 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/001-codock-local-orchestration/spec.md`

## Summary

Build Codock as a Go CLI plus persistent per-user daemon so multiple Docker Compose projects and named environments can expose stable `dev.test` HTTP names and same-port TCP endpoints without changing project files.
Codock uses the installed Compose CLI for canonical configuration and lifecycle, generated `!override` files for loopback-only ephemeral Docker publications, a native embedded Caddy gateway for HTTP, and one persistent loopback IP plus a Go TCP proxy for each generic TCP endpoint.
SQLite stores desired state, allocations, operations, and ownership evidence.
A narrowly scoped host helper owns the privileged `/etc/hosts`, macOS loopback-alias, and low-port listener operations; daily commands and the main daemon remain unprivileged.

## Technical Context

**Language/Version**: Go 1.26

**Primary Dependencies**: Go standard library, Caddy modules embedded as a native HTTP gateway, `modernc.org/sqlite`, `go.yaml.in/yaml/v3`, Docker Engine Go client, installed Docker Compose CLI 2.24.4+

**Storage**: SQLite for user-owned desired state and operations; root-owned host-change receipts; generated Compose overrides in platform state directories

**Testing**: Go `testing`, fuzz tests, race detector, golden/contract tests, real Compose and Docker integration tests, real HTTP/PostgreSQL/Redis E2E tests, dedicated macOS and Linux release hosts

**Target Platform**: Current and previous major macOS releases on amd64/arm64; supported Ubuntu LTS, Debian stable, Fedora current/previous, and Arch Linux on amd64/arm64; Docker Engine 28+ and Compose 2.24.4+

**Project Type**: Local CLI, per-user daemon, embedded HTTP gateway, and narrowly scoped privileged host helper

**Performance Goals**: `ps`, `endpoint`, and `doctor` complete under 2 seconds in at least 95 of 100 trials with 10 environments and 100 endpoints; stable endpoint recovery within 30 seconds after prerequisites become ready; hundreds of endpoints with low idle CPU and modest memory

**Constraints**: Stable names and canonical public ports; local-only exposure; no permanent project-file mutation; unprivileged daily operation; explicit and minimal setup elevation; private per-user state; no remote telemetry or internet dependency; no credential persistence; deterministic recovery; standard Docker inspection remains usable

**Scale/Scope**: One installation per local user, at least 10 concurrent environments and 100 endpoints, multiple project roots and explicit environments, HTTP plus generic TCP with PostgreSQL and Redis guarantees, seven public commands and uninstall

## Constitution Check

*GATE: Passed before Phase 0 and rechecked after Phase 1 design.*

| Area | Pre-research gate | Post-design evidence |
|---|---|---|
| Names Over Ports and stable interfaces | PASS: architecture must preserve one canonical public port across independent TCP endpoints and hide ephemeral bindings | One persistent loopback IP per TCP endpoint, exact HTTP host routes, durable allocations, and endpoint output contracts preserve stable external addresses |
| Compose compatibility | PASS: Compose remains authoritative and source semantics cannot be reimplemented partially | `docker compose config --format json` is canonical; Compose CLI owns lifecycle; Engine API only observes and reconciles resources |
| Source-file mutation | PASS: no source Compose, `.env`, or application file may be rewritten | Generated `!override` files live under Codock state paths; quickstart verifies source checksums and ordinary Compose escape hatch |
| Isolation | PASS: project/environment identity, Compose names, endpoints, networks, and owned volumes require collision checks | Data constraints reject conflicting identities and hostnames; explicit Compose project names and ownership labels isolate Docker resources; unsafe global names are rejected |
| Local-only and privilege | PASS: no wildcard listeners, root daemon, or daily elevation; any privileged surface must be typed and minimal | Docker upstreams bind `127.0.0.1`; selected projects with undeclared wildcard/non-loopback publications are rejected; public endpoints bind loopback; unprivileged daemon and gateway; helper accepts only records, aliases, and approved listener requests |
| Cross-platform behavior | PASS WITH VALIDATION GATE: macOS and Linux assumptions need independent proof before production implementation | Platform adapters isolate paths, services, peer credentials, aliases, and helper behavior; listed spikes and dedicated release hosts block unsupported claims |
| Reconciliation | PASS: desired and observed state, restart recovery, and idempotent external actions are mandatory | SQLite generations, durable operations, per-environment workers, Engine events, startup observation, and managed-set reconciliation cover drift and interruptions |
| Resource ownership | PASS: destructive behavior cannot rely on naming conventions | Docker labels plus database tokens and root-owned receipts are both checked before delete or reversal |
| Failure and diagnostics | PASS: partial outcomes must be explicit and actionable | Data model defines `ready`, `degraded`, `failed`, endpoint reasons, typed errors, `doctor` checks, and stdout/stderr contracts |
| Real infrastructure tests | PASS WITH VALIDATION GATE: mock-only evidence cannot complete any Docker, resolver, proxy, or platform behavior | Quickstart and research require real Compose, Docker, PostgreSQL, Redis, LAN-isolation, restart, helper, HTTP streaming, and macOS/Linux suites |
| Security boundaries | PASS: project input, Docker access, private files, sockets, generated config, and privileged IPC require explicit controls | Strict typed manifest and helper contracts, no shell expansion, local contexts only, restrictive modes, peer authentication, no gateway Docker socket, and no credentials in state/output |
| Simplicity | PASS: no Kubernetes, plugin system, distributed control plane, or speculative protocol adapters | One Go codebase, one per-user daemon, embedded gateway, SQLite, one helper, and interfaces only at Docker, resolver/helper, gateway, state, and proxy boundaries |
| Public contracts | PASS: manifest, CLI, daemon protocol, names, and statuses must be versioned and testable | JSON Schema, CLI contract, versioned daemon API, data model, exact hostname rules, and structured errors are documented under `contracts/` |
| Data safety | PASS: normal down preserves data and destructive deletion requires explicit selection plus ownership | Precommitted volume claims and generated random-token labels distinguish owned, ambiguous, external, and bind-mounted data; `down --volumes` requires matching durable and observed evidence; quickstart covers crash-window deletion trials |
| Inspectability and reversibility | PASS: generated and host state need diagnostics and uninstall paths | Generated overrides and managed resources are recorded; root receipts support repair and resumable uninstall; residual conflicts fail closed with manual recovery |

### ADR gate

The feature materially affects language, daemon architecture, persistent state, Docker integration, local name resolution, HTTP and TCP routing, privilege boundaries, supported platforms, and the manifest contract.
ADRs 0001 through 0016 are included in `docs/adr/` as proposed decisions.
They must be accepted through normal maintainer review before dependent production implementation is treated as approved.

### Validation gate

No `NEEDS CLARIFICATION` remains.
Some chosen mechanisms depend on host behavior and therefore require implementation spikes before productionization.
Failures in Compose replacement, private-stream canonical Compose handoff, Docker loopback isolation, macOS aliases, descriptor handoff, or supported Linux networking block dependent implementation and require an upstream design update.

## Project Structure

### Documentation (this feature)

```text
specs/001-codock-local-orchestration/
├── plan.md              # This file (/speckit.plan command output)
├── research.md          # Phase 0 output (/speckit.plan command)
├── data-model.md        # Phase 1 output (/speckit.plan command)
├── quickstart.md        # Phase 1 output (/speckit.plan command)
├── runtime-validation.md # Executed Docker/host spike evidence
├── contracts/
│   ├── cli.md
│   ├── codock.schema.json
│   ├── daemon-api.md
│   └── host-helper-api.md
└── tasks.md             # Phase 2 output (/speckit.tasks command - NOT created by /speckit.plan)
```

### Source Code (repository root)

```text
cmd/
├── codock/
└── codock-host-helper/

internal/
├── app/                  # CLI and daemon composition roots
├── cli/                  # command parsing, discovery, rendering, exit semantics
├── daemon/               # Unix-socket server, protocol negotiation, workers
├── domain/               # projects, environments, endpoints, operations, errors
├── manifest/             # strict codock.yaml loading and validation
├── compose/              # canonical config calls and generated overrides
├── docker/               # Engine inspection, events, labels, context validation
├── state/                # SQLite store and embedded migrations
├── reconcile/            # desired/actual diff and apply orchestration
├── endpoint/             # hostname derivation and endpoint formatting
├── allocator/            # persisted loopback allocation
├── proxy/
│   ├── tcp/              # listener and streaming forwarding lifecycle
│   └── http/             # embedded Caddy lifecycle and route reconciliation
├── resolver/             # desired host records and helper client
├── hosthelper/           # privileged typed server and platform operations
├── diagnostics/          # doctor checks and actionable problem model
├── platform/
│   ├── darwin/           # paths, launchd, lo0 aliases, peer credentials
│   └── linux/            # XDG, systemd, loopback checks, peer credentials
└── logging/              # structured local logs and redaction

schema/
└── codock-v1.schema.json

docs/
└── adr/

test/
├── contract/             # manifest, CLI, daemon, helper contracts
├── integration/          # real Compose, Docker, sockets, state, proxy, resolver
├── e2e/                  # multi-project, multi-environment, recovery, uninstall
└── fixtures/
    ├── simple-http/
    ├── postgres-redis/
    ├── conflicting-ports/
    ├── multi-project/
    ├── multi-environment/
    └── unsafe-compose/
```

**Structure Decision**: Use one Go module and keep implementation packages under `internal/` because Codock does not expose a Go library in this release.
The public binary and privileged helper have separate composition roots and dependency graphs so the helper cannot import Docker, Compose, state, or project-manifest execution code.
Infrastructure tests live outside package-local unit tests because they need shared Docker fixtures, host capability gates, and release-host orchestration.

## Complexity Tracking

> **Fill ONLY if Constitution Check has violations that must be justified**

No constitutional violations are accepted.
