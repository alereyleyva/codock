# Feature Specification: Codock Local Orchestration

**Feature Branch**: `001-codock-local-orchestration`

**Created**: 2026-08-12

**Status**: Ready for implementation

**Input**: Build Codock so developers can run several local Compose projects
through stable names without managing host-port conflicts.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Run projects without port conflicts (Priority: P1)

A developer starts two unrelated Docker Compose projects whose web, API,
PostgreSQL, and Redis services use the same ports.
Both projects become available through stable project-specific names without the
developer editing port mappings or looking up dynamically assigned ports.

**Why this priority**: Removing manual host-port allocation is Codock's core
product value and the minimum proof that the tool solves the stated problem.

**Independent Test**: Start two fixture projects with identical service ports,
then access every service through its Codock endpoint and verify that each
request or connection reaches the correct project.

**Acceptance Scenarios**:

1. **Given** two projects that each define web on port 3000, API on port 8080,
   PostgreSQL on port 5432, and Redis on port 6379, **When** the developer runs
   `codock up` in both projects, **Then** both environments become available
   without source-file edits or manual port reassignment.
2. **Given** both environments are running, **When** the developer uses each
   project's web, API, database, and Redis endpoint, **Then** every endpoint
   reaches only the service and data belonging to its project.
3. **Given** the source Compose files contain conflicting fixed host-port
   mappings, **When** Codock starts both projects, **Then** the projects still
   run concurrently, all other Compose settings and behavior are preserved, and
   the source files remain byte-for-byte unchanged.
4. **Given** the developer is in a nested project directory, **When** they run
   `codock up`, **Then** Codock uses the nearest ancestor `codock.yaml` and the
   Compose files it declares.
5. **Given** the two running projects declare `web`, `api`, `db`, and `redis`,
   **When** Codock reports their endpoints, **Then** each `main` environment uses
   `<project>.dev.test`, `api.<project>.dev.test`,
   `db.<project>.dev.test:5432`, and `redis.<project>.dev.test:6379`.
6. **Given** an HTTP endpoint sends a streaming response or keeps a connection
   open, **When** the developer accesses it by its Codock hostname, **Then** the
   response completes through the same endpoint without being truncated.

---

### User Story 2 - Run parallel project environments (Priority: P2)

A developer runs two environments of one logical project, such as `main` and a
feature branch, at the same time.
Each environment has distinct names and isolated data even though both use the
same Compose definition and service ports.

**Why this priority**: Parallel environments are required for worktrees,
side-by-side reviews, and debugging changes without stopping the main
environment.

**Independent Test**: Start the same project twice with explicit environment
names and prove that its endpoints, containers, networks, and default persistent
data do not collide.

**Acceptance Scenarios**:

1. **Given** a project already running as `main`, **When** the developer starts
   the same project as `feature-auth`, **Then** both environments run at once
   with distinct endpoint names and isolated services.
2. **Given** each environment contains different database data, **When** the
   developer connects through each stable database endpoint, **Then** each
   connection returns only that environment's data.
3. **Given** an explicit environment name is supplied, **When** Codock resolves
   the environment identity, **Then** the explicit name is used instead of the
   default.
4. **Given** a non-default `feature-auth` environment with `web` and `db`
   endpoints, **When** Codock reports their addresses, **Then** they are
   `feature-auth.<project>.dev.test` and
   `db.feature-auth.<project>.dev.test:5432`.
5. **Given** two simultaneous commands target different environments, **When**
   both run, **Then** each can finish without waiting for the unrelated
   environment.
6. **Given** a mutating command is already running for an environment, **When** a
   second mutating command targets that same environment, **Then** Codock waits
   for the first command to finish and applies the second command to the updated
   environment state.
7. **Given** another project location already uses the same project and
   environment names, or two declared names would produce one hostname,
   **When** the developer starts the conflicting environment, **Then** Codock
   blocks the start and identifies the names and locations in conflict.
8. **Given** `main` and `feature-auth` are both running, **When** the developer
   retrieves the database endpoint with
   `codock endpoint db --env feature-auth` and then runs
   `codock down --env feature-auth`, **Then** Codock targets `feature-auth` and
   the `main` environment and its endpoints remain available.

---

### User Story 3 - Use stable endpoints with normal tools (Priority: P3)

A developer lists active environments, retrieves a service endpoint, and uses
that endpoint in a browser, command-line client, API client, IDE, or database
tool without a Codock-specific network client.

**Why this priority**: Stable names only provide value when developers can find
and use them in their existing workflow.

**Independent Test**: Start one environment, inspect it with `codock ps` and
`codock endpoint`, then connect with standard HTTP, PostgreSQL, and Redis
clients.

**Acceptance Scenarios**:

1. **Given** an environment with active endpoints, **When** the developer runs
   `codock ps`, **Then** the result identifies the project, environment, service,
   status, and developer-facing endpoint.
2. **Given** a logical endpoint named `db`, **When** the developer runs
   `codock endpoint db`, **Then** the result is the stable database address with
   its canonical port and does not expose an internal binding.
3. **Given** a command requests machine-readable output, **When** it succeeds,
   **Then** its primary output is parseable and contains no human progress text.
4. **Given** valid Codock endpoints, **When** the developer uses a browser,
   `curl`, `psql`, or `redis-cli`, **Then** each client connects without an
   additional Codock networking component.
5. **Given** several tracked environments, **When** the developer filters
   `codock ps` by project or environment, **Then** every result matches the
   requested filter and no non-matching environment is shown.
6. **Given** an endpoint and an output format valid for that endpoint under the
   Release Contract, **When** the developer requests its address, URL, structured
   object, or environment-variable representation, **Then** the result contains
   the same stable hostname and public port in the requested representation and
   contains no credentials.
7. **Given** a TCP endpoint without a scheme, **When** the developer requests URL
   output, **Then** Codock explains that URL output requires a scheme and directs
   the developer to address output.

---

### User Story 4 - Preserve environments through lifecycle changes (Priority: P4)

A developer can stop or remove an environment safely, recreate a service, or
restart Codock without losing stable endpoint names or unintentionally deleting
persistent project data.

**Why this priority**: A daily development tool must recover from ordinary
container and process lifecycle events without turning endpoint details into a
maintenance task.

**Independent Test**: Start an environment, record its endpoints, recreate a
service and restart Codock, then verify the same endpoints work; finally run
`codock down` and confirm persistent data remains.

**Acceptance Scenarios**:

1. **Given** a running service with a stable endpoint, **When** its container is
   recreated, **Then** the original endpoint works again within 30 seconds after
   the service is ready, without user reconfiguration.
2. **Given** running environments, **When** Codock stops and restarts, **Then**
   containers remain running and endpoint access is restored within 30 seconds
   after Codock is available.
3. **Given** Docker restarts while environments are retained, **When** Docker and
   their services and required host capabilities become ready again, **Then**
   Codock restores the original endpoints within 30 seconds.
4. **Given** a verified host conflict remains after Codock restarts, **When** it
   prevents an endpoint from being restored, **Then** Codock marks that endpoint
   unavailable, identifies the conflict and remediation, and does not claim that
   recovery succeeded.
5. **Given** a running environment with data in environment-owned Compose
   volumes, **When** the developer runs `codock down` followed by `codock up`,
   **Then** that data remains readable.
6. **Given** the developer explicitly requests volume deletion during
   `codock down`, **When** the command completes, **Then** environment-owned
   Compose volumes are removed while bind-mounted data, externally managed
   volumes, other environments' data, and unrelated data remain unchanged.
7. **Given** Codock stops partway through `up` or `down`, **When** Codock restarts
   or the developer repeats the command, **Then** the environment converges to
   the requested state without duplicate endpoints, unintended exposure, or
   deletion of preserved data.
8. **Given** two environments are running, **When** the developer takes one down,
   **Then** the other environment and all of its endpoints continue working.

---

### User Story 5 - Diagnose blocked or degraded environments (Priority: P5)

A developer receives a precise explanation when configuration, Docker, local
networking, name resolution, or an endpoint prevents an environment from
becoming ready.
The developer can run `codock doctor` to see the affected capability and a
specific remediation.

**Why this priority**: Local networking failures are otherwise difficult to
distinguish and would undermine the time saved by automatic orchestration.

**Independent Test**: Inject representative configuration, port, resolver, and
Docker failures and verify that Codock identifies the affected resource, avoids
claiming full success, and gives a relevant next action.

**Acceptance Scenarios**:

1. **Given** an endpoint references a missing Compose service, **When** Codock
   validates the project, **Then** it names the endpoint and missing service,
   lists available services, and suggests a close match when one exists.
2. **Given** some endpoints start while another endpoint fails, **When** the
   operation finishes, **Then** Codock reports the environment as degraded and
   identifies which endpoints are available and unavailable.
3. **Given** a required local capability is unavailable, **When** the developer
   runs `codock doctor`, **Then** the result identifies the failed check, its
   impact, and a concrete remediation.
4. **Given** a manifest has an unsupported version, invalid slug, invalid port,
   unsupported endpoint kind, duplicate endpoint, unknown field, host
   networking, global container name, global volume name, globally named network,
   or external shared network, **When** Codock validates it, **Then** startup
   stops before any project change and the error identifies the exact
   unsupported value and an allowed alternative.
5. **Given** all requested services and endpoints are available, **When**
   `codock up` finishes, **Then** it reports `ready` and lists every endpoint;
   **Given** services run and at least one but not all requested endpoints are
   available, **Then** it reports `degraded` and lists every available and
   unavailable endpoint; **Given** project services cannot start or no requested
   endpoint is usable, **Then** it reports `failed`.
6. **Given** a likely VPN or restricted Docker conflict cannot be confirmed,
   **When** `codock doctor` reports it, **Then** the check is marked as a warning
   with a verification step rather than as a confirmed cause.

---

### User Story 6 - Adopt Codock without surrendering project control (Priority: P6)

A developer adds Codock to a standard Compose project while keeping source
configuration, normal Docker tooling, local-machine security, and a supported
removal path.

**Why this priority**: Adoption must be reversible and must not weaken the host
or create a proprietary runtime dependency.

**Independent Test**: Record project and host state, use Codock to run and remove
an environment, and verify that source files are unchanged, managed services
were not exposed to the LAN, ordinary Docker inspection still works, and every
Codock-owned host change can be removed.

**Acceptance Scenarios**:

1. **Given** a supported host where Codock has not been configured, **When** the
   developer runs `codock setup`, **Then** Codock verifies its required local
   capabilities, requests elevation only for the specific host changes that
   need it, and reports the host ready for daily unprivileged commands.
2. **Given** setup has completed or was interrupted, **When** the developer runs
   `codock setup` again, **Then** setup completes without duplicate host entries,
   duplicate resources, or loss of the host's pre-Codock settings.
3. **Given** a project managed by Codock, **When** the developer uses standard
   Docker inspection and logging commands, **Then** the project remains visible
   as ordinary Docker resources.
4. **Given** a managed database or cache, **When** a client connects through the
   machine's LAN address, **Then** the managed service is not reachable by
   default.
5. **Given** Codock has made local-machine changes during setup, **When** the
   developer runs `codock uninstall`, **Then** Codock restores the prior host
   settings, removes only verified Codock-owned changes, preserves project data,
   and reports any residual change with a manual recovery action.
6. **Given** setup has completed, **When** the developer performs daily
   environment operations, **Then** those operations do not require elevated
   privileges.
7. **Given** setup has completed, **When** another unprivileged local account
   attempts to issue Codock commands or read Codock-private data, **Then** access
   is denied by the normal operating-system permission model.
8. **Given** a manifest contains names, paths, or values intended to run commands
   or change files outside the project and Codock-owned locations, **When**
   Codock validates or uses it, **Then** no unintended command runs and no file
   outside an allowed location is changed.
9. **Given** a valid prepared project and no internet connection, **When** the
   developer runs setup and normal environment commands using already installed
   dependencies, **Then** core endpoint operation succeeds and no telemetry is
   sent.
10. **Given** Codock exposes a project, **When** a project service attempts to
    control an unrelated Docker resource through access introduced by Codock,
    **Then** the attempt is denied.
11. **Given** valid Compose configuration provides a project service with a
    username or password, **When** Codock starts, lists, stops, and restores the
    environment, **Then** Codock's endpoint output and private data contain
    neither credential.
12. **Given** a project previously used by Codock is down or Codock has been
    uninstalled, **When** the developer starts that project with ordinary Docker
    Compose, **Then** its expected services and preserved data work without
    repairing project files or using Codock-owned generated files.
13. **Given** `codock uninstall` stops after only some Codock-owned changes have
    been removed, **When** the developer runs it again, **Then** removal finishes
    without changing unrelated host settings or project data and reports any
    change that still requires manual recovery.
14. **Given** an existing Compose project, **When** the developer adds the
    minimal valid `codock.yaml` from the Release Contract and runs `codock up`,
    **Then** Codock starts the project and reports its stable endpoints without
    requiring another project-file change.

### Edge Cases

- The project manifest is missing, uses an unsupported version, contains unknown
  properties, invalid ports, malformed names, duplicate endpoints, or
  an endpoint kind outside the supported scope.
- An endpoint references a service that does not exist in the effective Compose
  project, or its target port cannot be determined.
- A Compose project declares a global container name, global volume name, host
  networking, a globally named or external shared network, or another setting
  that can break isolation.
- Two projects, environments, or endpoints normalize to the same name.
- A required hostname, local address, or canonical port is already owned by an
  unrelated process.
- Port 80 is unavailable, so the advertised HTTP URL cannot be honored.
- Docker or Docker Compose is unavailable, incompatible, configured through a
  non-default context, or operating with restricted capabilities.
- A local name no longer resolves to the endpoint Codock reports.
- The Codock process exits during a partially applied `up` or `down` operation.
- Two commands target different environments concurrently, or two mutating
  commands target the same environment concurrently.
- A project directory has moved or been deleted while Codock still tracks its
  environment.
- A VPN or platform-specific networking rule conflicts with local endpoint
  resolution or reachability.
- A user asks to delete an ambiguous resource whose Codock ownership cannot be
  verified.
- Valid project service configuration contains credentials; Codock must not copy
  them into endpoint output or Codock-private data.

## Requirements *(mandatory)*

### Scope

This specification covers Codock's first product-complete local orchestration
release:

- project discovery from a versioned project manifest;
- explicit project and environment identity;
- concurrent Docker Compose projects and project environments;
- stable local HTTP hostnames;
- stable generic TCP endpoints, with PostgreSQL and Redis guaranteed on their
  canonical ports;
- local name resolution and environment isolation;
- `codock setup`, `codock up`, `codock down`, `codock ps`, `codock endpoint`,
  `codock doctor`, and `codock uninstall`;
- recovery after service recreation and Codock restart;
- safe setup and removal of Codock-owned local changes;
- macOS and Linux support.

The following are outside this release:

- automatic manifest generation and automatic Git-derived environment names;
- trusted local HTTPS and local certificate management;
- `logs`, `exec`, `open`, garbage collection, shell completion, GUI, tray, and
  IDE integrations;
- UDP, public tunnels, remote or multi-host development, and LAN exposure;
- specialized support for Kafka or complex distributed service topologies;
- Windows, alternative container runtimes, Kubernetes, production deployment,
  cloud deployment, secrets management, and a plugin marketplace;
- automatic mutation of project Compose files or `.env` files.

### Release Contract

- The project manifest is named `codock.yaml` and uses schema version `1`.
- A minimal valid manifest has this shape:

  ```yaml
  version: 1
  project: payments

  endpoints:
    web:
      service: frontend
      kind: http
      target_port: 3000

    db:
      service: postgres
      kind: tcp
      target_port: 5432
      scheme: postgresql
  ```

- `version`, `project`, and `endpoints` are required top-level properties.
  `compose` is optional and may contain `files`, an ordered non-empty list of
  project-relative Compose file paths.
  `endpoints` is a non-empty map keyed by endpoint slug.
  Every endpoint requires `service`, `kind`, and `target_port`.
  `public_port` and `scheme` are optional for TCP endpoints.
  No other properties are accepted in this release.
- Each endpoint target and public port is from 1 through 65535.
  HTTP endpoints use `http://<hostname>` on public port 80.
  Codock reports the endpoint as unavailable rather than substituting another
  public port when port 80 cannot be used.
  A TCP public port defaults to its target port, and an optional scheme may
  describe URL output without containing credentials.
- Project, environment, and endpoint slugs contain 1 through 63 lowercase ASCII
  letters, digits, or hyphens, with no leading or trailing hyphen.
  Codock rejects invalid slugs rather than changing them silently.
- If the manifest lists Compose files, Codock respects their declared order.
  If it does not, Codock uses Docker Compose's conventional project discovery.
- Compose control files reached through `include`, `extends.file`, and
  interpolation environment-file settings MUST use static project-relative paths
  that remain under the discovered project root in this release.
  Codock rejects dynamic or out-of-project control paths before project mutation.
  Other accepted Compose settings retain normal Compose semantics.
- Unknown manifest properties, duplicate endpoint names, references to missing
  services, host networking, explicit global container or volume names, and
  globally named or external shared networks are rejected in this release.
- A selected service host publication is accepted only when it is declared as a
  Codock endpoint that Codock replaces or already binds to an explicit loopback
  address.
  Wildcard and non-loopback publications are rejected before project mutation
  because this release does not expose project services to the LAN.
- HTTP and generic TCP are the supported endpoint kinds.
  PostgreSQL on 5432 and Redis on 6379 are required release guarantees.
  Protocols that advertise their own topology, UDP, and trusted HTTPS are not
  supported in this release.
- `codock up`, `codock down`, and `codock endpoint` accept `--env <name>` to
  select a non-default environment.
  Without `--env`, these commands target `main`.
- `codock down` also accepts `--project <name>` when the tracked project's
  manifest cannot be discovered and `--forget` to release a successfully
  stopped environment's retained identity and endpoint allocations while
  preserving data by default.
- `codock down` preserves data.
  `codock down --volumes` also deletes verified volumes created for the selected
  environment, but never bind-mounted paths, externally managed volumes, or
  volumes belonging to another environment.
- `codock ps` accepts `--project`, `--env`, and `--json`.
  `codock endpoint <name>` accepts `--format address`, `url`, `json`, or `env`.
  HTTP endpoints always have a URL.
  TCP URL output requires `scheme`; without it, `--format url` fails with a
  message directing the developer to use `address` or add `scheme`.
- An environment is `ready` when its requested services are running and all
  requested endpoints are usable.
  It is `degraded` when at least one requested endpoint is usable but at least
  one requested service is not running or at least one requested endpoint is not
  usable.
  It is `failed` when no requested endpoint is usable.
  Requested services are all services selected by the effective Compose
  configuration for the current `up` operation.
- The first supported release targets macOS 15 and 26, Ubuntu 24.04 LTS, and
  Debian 13 on vendor-supported amd64 and arm64 hardware.
  Fedora, Arch Linux, RPM, and Homebrew packaging are deferred until this
  smaller matrix passes the complete release contract.
  Supported Docker installations must still receive upstream security support
  and provide Docker Engine 28 or newer and Docker Compose 2.24.4 or newer.
  Release documentation lists the exact versions validated for each release.

### Functional Requirements

- **FR-001**: Codock MUST locate the nearest project manifest by searching from
  the developer's current directory toward its ancestors.
- **FR-002**: Codock MUST accept and reject project manifests according to the
  Release Contract before starting an environment.
- **FR-003**: Every validation failure MUST identify the invalid field or
  resource, explain why it is invalid, and provide a corrective action or a list
  of valid alternatives when available.
- **FR-004**: Codock MUST respect the project's effective Docker Compose service
  definition and configured file order within the Release Contract's control-file
  boundary.
  It MAY replace conflicting host-port mappings for managed endpoints but MUST
  preserve all other Compose settings and behavior accepted by the Release
  Contract.
- **FR-005**: Codock MUST NOT modify project-owned Compose files, `.env` files,
  or application source during normal operation.
- **FR-006**: Codock MUST identify an environment by its logical project and
  environment names, use `main` when no environment is specified, and give an
  explicit environment selection precedence over the default.
- **FR-007**: Codock MUST reject a new environment when its project and
  environment names or generated endpoint hostnames conflict with a tracked
  environment at another project location.
- **FR-008**: Codock MUST isolate each environment's services, networks, endpoint
  names, and environment-owned volumes from every other project and environment.
- **FR-009**: Codock MUST block the isolation-breaking settings listed in the
  Release Contract and explain the project change needed to continue.
- **FR-010**: A developer MUST be able to run at least two independent Compose
  projects with identical service ports and fixed host-port mappings at the
  same time without manual port assignment.
- **FR-011**: A developer MUST be able to run at least two explicitly named
  environments of the same project at the same time without endpoint, runtime,
  network, or environment-owned data collisions.
- **FR-012**: Codock MUST assign deterministic, project-scoped hostnames under
  `dev.test`.
  In `main`, the logical `web` endpoint MUST use
  `<project>.dev.test`; other endpoints MUST use
  `<endpoint>.<project>.dev.test`.
  In a non-default environment, `web` MUST use
  `<environment>.<project>.dev.test`; other endpoints MUST use
  `<endpoint>.<environment>.<project>.dev.test`.
- **FR-013**: HTTP endpoints MUST route requests by their advertised hostname to
  the matching environment and service, including ordinary streaming and
  long-lived development requests.
- **FR-014**: Independent TCP endpoints of the same service type MUST be usable
  simultaneously through different stable hostnames and the same canonical
  public port.
- **FR-015**: PostgreSQL endpoints MUST be usable by standard PostgreSQL clients
  on port 5432, with each endpoint reaching only its assigned environment.
- **FR-016**: Redis endpoints MUST be usable by standard Redis clients on port
  6379, with each endpoint reaching only its assigned environment.
- **FR-017**: Managed services MUST be reachable only from the local machine by
  default and MUST NOT be exposed through the machine's LAN addresses.
- **FR-018**: Codock and all daily commands MUST run as the current user, not as
  root, and without requesting elevated privileges.
- **FR-019**: Codock's private data and commands MUST use platform-appropriate
  permissions that deny access to other unprivileged local accounts.
- **FR-020**: Project-controlled names, paths, and values MUST NOT cause Codock to
  run unintended commands or change files outside the project and Codock-owned
  locations.
- **FR-021**: Project services MUST NOT be able to control unrelated Docker
  resources through access introduced by Codock.
- **FR-022**: `codock setup` MUST verify required local capabilities, explain
  every host change, and request elevation only for a specific change that the
  operating system does not permit the current user to make.
- **FR-023**: Repeating or resuming setup MUST converge to one valid setup without
  duplicate changes and without losing the host's pre-Codock settings.
- **FR-024**: `codock up` MUST use the Release Contract's `ready`, `degraded`, and
  `failed` definitions and list every endpoint that became available.
- **FR-025**: `codock ps` MUST list project, environment, service, status, and
  endpoint for tracked environments and support project, environment, and
  JSON result selection without showing temporary internal host addresses or
  ports.
- **FR-026**: `codock endpoint` MUST return a selected endpoint in every format
  defined by the Release Contract without exposing temporary internal host
  addresses, internal ports, or credentials.
- **FR-027**: `codock down` MUST remove the selected environment's active
  services and endpoints while preserving environment-owned volumes, bind
  mounts, and external volumes by default.
- **FR-028**: `codock down --volumes` MUST delete only volumes created for and
  verified as owned by the selected environment.
- **FR-029**: Codock MUST preserve endpoint names across service recreation,
  Docker restart, and Codock restart.
  Once Docker, Codock, and the target service are ready, Codock MUST restore each
  endpoint within 30 seconds.
  If an independently verified external blocker prevents recovery, Codock MUST
  mark the endpoint unavailable and provide remediation; this diagnostic does
  not count as successful recovery.
- **FR-030**: Interrupted or repeated `up` and `down` operations MUST converge to
  the latest requested state without duplicate endpoints, unintended exposure,
  or deletion of data that the command did not select for deletion.
- **FR-031**: Codock MUST never report complete success after a partial failure;
  it MUST identify the environment as degraded or failed and list affected
  endpoints with remediation.
- **FR-032**: Operations on different environments MUST be able to proceed
  concurrently.
  Mutating operations on the same environment MUST run in request order against
  the latest completed state.
- **FR-033**: `codock doctor` MUST check the release target, Docker and Compose
  availability, Codock availability and compatibility, local name and endpoint
  reachability, routing, retained environments, and detectable VPN or restricted
  Docker conflicts.
- **FR-034**: Every failed diagnostic check MUST explain its user impact and
  provide a concrete remediation or investigation step.
- **FR-035**: Commands that support machine-readable output MUST write only the
  primary structured result to standard output and send progress or diagnostics
  separately.
  Normal `up`, `ps`, `endpoint`, and `doctor` output MUST NOT show temporary
  internal host addresses or ports.
- **FR-036**: Codock MUST distinguish its changes and resources from user-owned
  and third-party resources and MUST verify ownership before changing or
  deleting a resource.
- **FR-037**: Shutting down one environment MUST NOT disrupt any other running
  environment or endpoint.
- **FR-038**: Codock-managed environments MUST remain visible to standard Docker
  inspection and logging tools, and a project MUST remain runnable through
  ordinary Docker Compose without permanent Codock mutations.
- **FR-039**: Codock MUST NOT store project credentials or include credentials in
  endpoint output by default.
- **FR-040**: `codock uninstall` MUST restore pre-Codock host settings, remove
  only verified Codock-owned host changes, preserve project data, and report any
  change it cannot reverse with a manual recovery action.
  Repeating an interrupted uninstall MUST safely continue toward that result.
- **FR-041**: The primary multi-project, multi-environment, recovery, setup,
  uninstall, security, local-only, and data-safety journeys MUST behave
  consistently on every target in the Release Contract.
- **FR-042**: Codock MUST NOT send remote telemetry or make core operation depend
  on an external analytics service in this release.
- **FR-043**: With Codock already available locally, `ps`, `endpoint`, and
  `doctor` MUST return their complete first result within the performance target
  defined in SC-007.
- **FR-044**: Setup, project startup, endpoint discovery, and connection errors
  MUST provide enough guidance for a first-time Codock user who already knows
  Docker Compose to complete the onboarding task defined in SC-006.

### Requirement Acceptance Coverage

| Requirements | Acceptance evidence |
|---------------|---------------------|
| FR-001 to FR-005 | User Story 1 scenarios 3-4; User Story 5 scenarios 1 and 4 |
| FR-006 to FR-012 | User Story 1 scenarios 1-5; User Story 2 scenarios 1-4 and 7-8; User Story 5 scenario 4 |
| FR-013 to FR-017 | User Story 1 scenarios 2, 5-6; User Story 3 scenario 4; SC-001, SC-004, and SC-009 |
| FR-018 to FR-023 | User Story 6 scenarios 1-2, 4, and 6-10; SC-009 |
| FR-024 to FR-026 | User Story 3 scenarios 1-3 and 5-6; User Story 5 scenarios 2 and 5 |
| FR-027 to FR-031 | User Story 4 scenarios 1-8; User Story 5 scenarios 2 and 5; SC-005 and SC-010 |
| FR-032 to FR-035 | User Story 2 scenarios 5-6; User Story 3 scenario 3; User Story 5 scenarios 3 and 6 |
| FR-036 to FR-040 | User Story 3 scenario 6; User Story 4 scenarios 6 and 8; User Story 6 scenarios 3, 5, and 11-13; SC-010 |
| FR-041 to FR-044 | User Story 6 scenarios 1-14; SC-006 to SC-008, SC-011, and SC-012 |

### Key Entities

- **Project**: A logical software project with a stable slug, a root location,
  one versioned manifest, and one or more environments.
- **Environment**: A running or retained instance of a project, identified by a
  project and environment name, with a reported status and isolated services and
  data.
- **Service**: A service declared by the project's effective Compose definition
  and referenced by zero or more endpoints.
- **Endpoint**: A host-accessible representation of one service, with a logical
  name, HTTP or TCP kind, stable hostname, public port, destination service, and
  availability status.
- **Environment-Owned Volume**: Persistent project data created for one Codock
  environment and eligible for deletion only when that environment is selected
  with the explicit volume-deletion option.
- **External Data Location**: A bind-mounted host path or externally managed
  volume that Codock never deletes.
- **Codock-Owned Change**: A local-machine or Docker change created by Codock,
  associated with a known purpose and removal path, and safe for Codock to
  reverse after ownership verification.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: In an automated acceptance run, two projects that each expose web
  on 3000, API on 8080, PostgreSQL on 5432, and Redis on 6379 run concurrently,
  and 100% of their eight Codock endpoints reach the correct isolated service.
- **SC-002**: The same acceptance run requires zero manual host-port changes,
  exposes zero temporary internal host addresses or ports in normal command
  output, and leaves all project source files byte-for-byte unchanged.
- **SC-003**: Two environments of the same project run concurrently in 100% of
  20 repeated acceptance runs, with no cross-environment endpoint or default
  data collisions.
- **SC-004**: PostgreSQL clients connect simultaneously to at least two distinct
  projects on public port 5432, and Redis clients connect simultaneously to the
  same projects on public port 6379, with 100% correct data isolation.
- **SC-005**: Under controlled conditions where Docker, Codock, the target
  service, and required host capabilities become available, stable endpoint
  names remain unchanged and become usable again within 30 seconds in 100% of
  20 service-recreation trials, 20 Codock-restart trials, and 20 Docker-restart
  trials on every release target.
- **SC-006**: At least 9 of 10 developers who use Docker Compose but have not used
  Codock can configure a prepared supported host, start a valid sample project,
  and find all endpoints in under 10 minutes without assistance, source edits,
  manual network edits, or host-port inspection.
- **SC-007**: For each of `ps`, `endpoint`, and `doctor`, at least 95 of 100 timed
  trials return the complete first result in under 2 seconds with 10 active
  environments and 100 endpoints on a release-reference host with four logical
  CPU cores, 8 GB of available memory, and local solid-state storage.
- **SC-008**: At least 9 of the 10 SC-006 participants correctly identify the
  affected resource and recommended next action in at least four of five
  scripted failures covering manifest validation, Docker availability, endpoint
  conflict, local name resolution, and partial startup.
- **SC-009**: In security acceptance testing, 100% of managed HTTP, PostgreSQL,
  and Redis endpoints are unreachable through the host's normal LAN addresses
  unless a future explicit exposure feature is enabled.
- **SC-010**: After normal shutdown and Codock removal, 100% of environment-owned
  volumes selected for preservation, bind-mounted data, external volumes, and
  unrelated resources remain intact.
  Explicit volume deletion removes 100% of only the selected environment-owned
  volumes in 20 repeated data-safety trials.
- **SC-011**: SC-001 through SC-005, SC-009 through SC-010, and User Story 6
  scenarios 1-13 pass on every operating-system, architecture, Docker, and
  Compose combination listed for the release under the Release Contract.
- **SC-012**: After completing both a manual-port baseline task and the equivalent
  Codock task in alternating order, at least 8 of the 10 SC-006 participants
  prefer stable named endpoints and connect to the correct web, PostgreSQL, and
  Redis services in two simultaneous projects without assistance.

### Measurement Protocol

- SC-001 through SC-005 and SC-009 through SC-011 use prepared projects with
  known distinct HTTP responses and distinct PostgreSQL and Redis data.
- Recovery timing starts when the recreated service, Docker, or Codock reports
  itself ready and ends when the original endpoint succeeds.
  The recovery fixture verifies port 80, required canonical TCP ports, local
  name resolution, and all other host prerequisites before every trial.
  A trial with a fixture failure is discarded and rerun; an endpoint failure
  after successful prerequisite verification counts as a failed recovery trial.
- SC-006 timing starts before `codock setup` on a supported host with Codock and
  Docker already installed and ends when the participant correctly lists and
  uses every sample endpoint.
- SC-007 timing starts at command invocation and ends when complete primary
  output is available.
  Trials run after the 10 environments and 100 endpoints have been created and
  exclude project service startup time.
- SC-008 uses the same ten participants as SC-006 and the same five failure
  scripts for every participant.
- SC-012 compares the same connection task with manually assigned host ports and
  with Codock names.
  Half the participants perform the Codock task first and half perform the
  manual-port task first.

## Assumptions

- The developer has a release target and Docker installation allowed by the
  Release Contract and has permission to run project containers.
- Projects provide a valid `codock.yaml` manifest for this release; automatic
  manifest generation is deferred.
- The default environment is `main` unless the developer supplies another name.
  Automatic Git branch and worktree name inference is deferred.
- The default local domain is `dev.test`.
- Stable browser-facing endpoints use local HTTP in this release. Trusted local
  HTTPS and certificate trust management are deferred, so Codock does not claim
  secure-context browser behavior yet.
- Generic TCP endpoints are supported when the service can be reached through a
  stable hostname and port without protocol-specific address advertisement.
  PostgreSQL and Redis are the guaranteed TCP validation targets.
- Applications continue to use normal Compose service names for communication
  inside their project environment. Codock endpoints are primarily for host
  tools and host applications.
- Project credentials remain owned by the project and the developer. Codock
  provides endpoint location metadata without becoming a secrets manager.
- Setup may request explicit elevation for narrowly scoped operating-system
  integration. Daily environment operations do not run with elevated privilege.
- Remote telemetry is disabled and no internet connection is required for core
  endpoint operation.

### Dependencies

- An operating-system, architecture, Docker Engine 28 or newer, and Docker
  Compose 2.24.4 or newer combination allowed by the Release Contract and listed
  in the release's tested support matrix.
- Local-machine permission to establish name resolution and local-only service
  endpoints during explicit setup.
- Projects whose service behavior is compatible with HTTP hostname routing or
  generic TCP forwarding; protocols that advertise their own external topology
  require separate future support.
