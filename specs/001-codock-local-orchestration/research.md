# Phase 0 Research: Codock Local Orchestration

This document resolves the technical choices needed for the implementation plan.
Decisions that affect long-lived architecture also have proposed ADRs under `docs/adr/`.

## Implementation language

**Decision**: Use Go 1.26 and build release binaries for `darwin/amd64`, `darwin/arm64`, `linux/amd64`, and `linux/arm64`.

**Rationale**: Go produces standalone binaries, has suitable networking and process APIs, supports the release targets, and keeps the CLI, daemon, and host helper in one codebase.
The repository should pin the latest supported Go 1.26 patch in CI and avoid a `toolchain` directive that could trigger downloads during an offline build.

**Alternatives considered**:

- Rust offers strong systems guarantees but would slow initial delivery and has a less direct Docker Compose integration path.
- TypeScript and Python require a runtime or a more involved packaging model.

## Process architecture

**Decision**: Ship `codock` as the public binary with internal daemon and gateway modes, plus a separate, narrowly scoped `codock-host-helper` installed by a trusted platform package and activated by `codock setup`.
The CLI remains short-lived.
A per-user daemon owns desired state, Docker reconciliation, endpoint allocation, TCP forwarding, and gateway configuration.
The HTTP gateway runs as an unprivileged child process using Caddy embedded in the Codock binary.

**Rationale**: Long-lived listeners and Docker event handling require a persistent process.
A separate helper keeps privileged parsing and filesystem access out of the main binary.
Embedding Caddy avoids a runtime download while retaining a tested HTTP proxy implementation.

**Alternatives considered**:

- A CLI-only design cannot preserve listeners or reconcile after the initiating command exits.
- Running the full daemon as root violates least privilege.
- Separate public `codockd` and Caddy installations add packaging and version-management work without user value.

## CLI and daemon protocol

**Decision**: Use typed JSON over HTTP/1.1 on a private Unix domain socket.
Expose an unversioned handshake and versioned `/v1` resources.
The handshake negotiates the highest protocol version supported by both processes and returns a structured compatibility error when no version overlaps.

**Rationale**: Go's standard HTTP stack works over Unix sockets, JSON is inspectable, and the release operations are request/response or pollable long-running operations.
The private parent directory, peer credentials, socket mode, and process lock form the local security boundary.

**Alternatives considered**:

- ConnectRPC is useful if schema-generated clients or streaming become necessary, but it is not needed for the first contract.
- gRPC adds HTTP/2 and code-generation complexity.
- Direct CLI access to the state database would bypass daemon ordering and reconciliation.

## Persistent state

**Decision**: Use SQLite through `modernc.org/sqlite`.
Only the daemon opens the database.
Enable foreign keys, WAL mode, `synchronous=FULL`, and a finite busy timeout.
Embed ordered migrations and apply them transactionally before serving the socket.

**Rationale**: Codock state is relational and includes ownership, desired generations, operations, allocations, and observed resources.
SQLite provides transactions, constraints, migrations, and direct inspectability.
The selected driver avoids CGO for cross-compilation.

**Alternatives considered**:

- bbolt is pure Go and durable but would move relational integrity, indexes, and migration rules into application code.
- JSON snapshots make multi-entity updates and crash recovery harder.
- `mattn/go-sqlite3` requires CGO toolchains for every release target.

## Effective Compose configuration

**Decision**: Treat the installed `docker compose` CLI as the authority for interpolation, file merging, profiles, path resolution, and lifecycle operations.
Run `docker compose config --format json` before and after adding generated files.
Use the Engine API for container inspection, assigned-port discovery, events, labels, and reconciliation.

**Rationale**: This preserves Compose semantics without reimplementing them.
The Engine API is better suited to long-running observation than parsing CLI output.
Every operation resolves one Docker context and uses the same daemon for Compose and Engine calls.

**Alternatives considered**:

- `compose-go` can build models but does not own lifecycle behavior.
- The Compose SDK raises the minimum dependency and Compose version without a current benefit.
- Engine-only orchestration would reimplement Compose.

## Generated port overrides

**Decision**: Require Docker Compose 2.24.4 or newer and use `!override` for each affected service's complete effective `ports` list.
Replace managed target-port bindings with long syntax that sets `host_ip: 127.0.0.1`, omits `published`, and preserves the target protocol and other relevant attributes.
Preserve unrelated port publications.
Render the final effective model and reject any managed wildcard or fixed host binding that remains.
Reject the project before mutation if any other selected service publication binds a wildcard or non-loopback host address; Codock does not silently rewrite undeclared publications.

**Rationale**: Normal Compose list merging can append port entries instead of replacing them.
`!override` gives explicit replacement semantics and became reliable for this use in Compose 2.24.4.
Post-render validation protects the local-only and no-conflict guarantees.

**Alternatives considered**:

- A two-file `!reset` sequence supports some older Compose versions but expands the compatibility matrix.
- Editing source Compose files is prohibited.
- Recreating the Compose model through the Engine API would lose Compose behavior.

## Compose file path confinement

**Decision**: Require every `compose.files` entry to be a relative path without a parent-directory segment.
Apply the same boundary to conventional Compose discovery.
Open each selected source beneath the canonical project root with descriptor-relative, no-follow operations, verify it is a regular file, and hold its bytes only in daemon memory for the operation.
Recursively inspect the static Compose control graph for top-level `include` entries, include environment/project-directory values, service `extends.file` references, and service interpolation `env_file` inputs.
Every control path must be static, project-relative, free of parent traversal, and opened beneath the same project root; dynamic interpolation in a control path is rejected with a corrective error.
Provide the captured control graph to the first `docker compose config` call through a private mirrored FIFO namespace whose nodes stream validated in-memory bytes and whose included-project discovery inputs are explicit.
Read project and included-project `.env` inputs into memory through the same boundary and disable all automatic environment-file discovery and Compose input override variables.
Compose renders the canonical, interpolated, path-resolved model to a captured memory stream.
Codock remaps private-namespace runtime paths back to their validated original project paths, applies its generated ownership and port changes in memory, validates the final model, and streams that canonical model through a private pipe to lifecycle commands.
Convert captured file-backed configs to Compose config `content` in the canonical model.
Convert file-backed secrets to Compose environment sources and pass their values only in the lifecycle process environment.
Reject secret files larger than 128 KiB or containing NUL bytes because process environments cannot carry them safely.
This avoids the runtime bind-mount behavior that makes config and secret FIFOs unusable with OrbStack.
Other application runtime paths, such as build contexts and bind mounts, retain ordinary Compose semantics; Codock does not execute them through a shell or grant them authority beyond the Docker access the current user already has.
Never persist source Compose bytes, `.env` bytes, interpolated Compose output, or Compose subprocess output that can contain credentials.
Pipe nodes and sensitive buffers are removed or cleared on completion and startup recovery, and no sensitive subprocess stream reaches logs or normal output.
Recheck source identity and digest after rendering to detect concurrent edits and ask the user to retry.

**Rationale**: Schema syntax checks and pathname validation cannot prevent a swap before Compose reopens the path.
Compose never receives a user-controlled Compose pathname, so a later replacement cannot change the configuration it applies.
The canonical in-memory handoff ensures lifecycle commands do not reopen Compose control files, while runtime project inputs keep their documented Compose behavior.
FIFO control endpoints, config content, and environment-backed secrets avoid storing source or interpolated credentials in Codock-private files.
The daemon has Docker authority and must not let project-controlled manifest paths select configuration outside the discovered project boundary.

**Alternatives considered**:

- Allowing arbitrary absolute paths contradicts the release contract's project-relative rule.
- String-prefix checks do not protect against `..`, symlinks, or path-prefix collisions.
- Passing a previously validated absolute pathname to Compose leaves a time-of-check/time-of-use race.
- Letting Compose discover unsnapshotted `include`, `extends.file`, or environment files recreates the same escape through a transitive input.
- Persisting a private mirror or rendered effective model can copy project credentials into Codock state and is prohibited.

## Docker version and context support

**Decision**: Set Docker Engine 28 as the minimum release line and require an upstream-supported Engine and Compose installation.
Support local Docker contexts, including Docker Desktop and rootless Docker when capability checks pass.
Reject remote SSH or TLS contexts because Codock's data plane and resolver are local to the CLI host.

**Rationale**: Docker documents that localhost-published ports could be reached from the same layer-2 network on Engine versions older than 28.
Remote daemons cannot satisfy local endpoint routing without a remote data plane or tunnel.

**Alternatives considered**:

- Supporting older Engines would need a separately tested firewall mitigation.
- Treating a remote context as local would advertise endpoints that cannot reach the remote containers safely.

## Docker-side endpoint exposure

**Decision**: Publish every managed HTTP or TCP target to an automatically assigned host port bound to `127.0.0.1`.
Native host proxies connect to that binding.
Discover and refresh it through Engine inspection after startup and container events.

**Rationale**: This path works across Docker Desktop's VM boundary and native Linux without direct container-IP routing or a shared cross-project network.
The temporary binding remains local and never appears in normal CLI output.

**Alternatives considered**:

- Direct container IP routing is not portable to Docker Desktop.
- A gateway container would require platform-specific host routing or access to every project network.
- Fixed host ports recreate the conflict Codock exists to remove.

## TCP endpoint allocation

**Decision**: Use a configurable `127.80.0.0/16` default and allocate one loopback address per TCP endpoint from a flat global pool.
Hash the stable endpoint ID to choose the first candidate, probe on first allocation, and persist the chosen address.
Reserve boundary addresses and verify route, alias, listener, and durable ownership conflicts before assignment.
A conflict with an existing persisted endpoint makes that endpoint unavailable instead of silently changing its address.

**Rationale**: DNS names cannot distinguish generic TCP connections that arrive at the same IP and port.
A flat pool uses the address space better than reserving a `/24` for every environment while persistence keeps allocations stable and inspectable.

**Alternatives considered**:

- Per-environment `/24` blocks are easier to recognize but cap practical environment count and waste addresses.
- Arbitrary public ports violate the Names Over Ports invariant.
- Protocol inspection cannot provide generic TCP hostname routing.

## Platform loopback behavior

**Decision**: On Linux, bind addresses in `127.0.0.0/8` directly after capability checks.
On macOS, have the host helper reconcile explicit `/32` aliases on `lo0` before the daemon binds them.
Treat these as validation-gated decisions until the supported-platform spikes pass.

**Rationale**: Linux normally routes the full block as loopback.
macOS commonly requires the address to exist as an interface alias before an unprivileged process can bind it.
The behavior must be proven on every claimed platform rather than inferred from one operating system.

**Alternatives considered**:

- Using only `127.0.0.1` prevents same-port generic TCP endpoints.
- Per-endpoint non-loopback interfaces increase privilege and route complexity.

## TCP forwarding

**Decision**: Implement TCP forwarding in Go with one accept loop per endpoint and two concurrent `io.Copy` operations per connection.
After clean EOF, call `CloseWrite` on the destination and allow the reverse direction to finish.
On cancellation or a hard error, close both connections.

**Rationale**: This streams without full buffering and preserves protocols where one peer half-closes before reading the response.
The daemon already needs direct ownership of each TCP listener for dynamic target reconciliation.

**Alternatives considered**:

- Full-close after the first copy can truncate valid protocol exchanges.
- A separate generic proxy adds another deployment dependency without reducing Codock's lifecycle responsibility.

## HTTP routing

**Decision**: Use one native Caddy gateway embedded in Codock and controlled from the daemon through a private Unix socket.
Run HTTP only on `127.0.0.1:80` for this release and disable automatic HTTPS.
Route each exact hostname to its Docker-assigned loopback upstream.
Do not give the gateway Docker access.

**Rationale**: Caddy already handles streaming, WebSockets, server-sent events, large requests, and safe configuration replacement.
Native deployment can reach Docker's host loopback publications on both Docker Desktop and Linux.

**Alternatives considered**:

- A custom `httputil.ReverseProxy` would be smaller but would make Codock responsible for more HTTP edge behavior despite the source architecture's explicit preference not to build a proxy.
- A container gateway creates cross-platform host-reachability and project-network access problems.
- Traefik and nginx either favor Docker discovery or require more configuration plumbing for no clear release benefit.

## Low ports and privileged host operations

**Decision**: Install a root-owned host helper during explicit setup.
It authenticates the installing UID with kernel peer credentials and exposes only typed operations for Codock's hosts block, macOS loopback aliases, and listener acquisition on approved loopback addresses.
For a privileged port, the helper binds the validated socket and passes its descriptor to the unprivileged process.
It accepts no shell commands, arbitrary paths, raw file content, Docker operations, or project directories.

**Rationale**: Port 80, optional TCP ports below 1024, `/etc/hosts`, and macOS interface aliases cannot be managed portably by an ordinary user.
The helper lets daily commands remain under the current user without repeated elevation prompts and keeps the privileged code surface small.

**Alternatives considered**:

- Running the daemon as root violates the constitution.
- Broad sudo rules, setuid on the main binary, and broad capabilities expose too much authority.
- Silently changing public ports would break the endpoint contract.

## Privileged helper installation and upgrade

**Decision**: Treat helper installation as package installation, not daemon runtime behavior.
On macOS, distribute it through a signed native installer whose package and helper signatures are anchored to the documented Codock Developer ID identity.
On Linux, install it through a signed system package verified by the platform package manager and Codock's documented release signing key.
These packages place the helper and fixed service definition directly in root-owned locations and record package ownership.
`codock setup` verifies helper ownership, mode, platform signature or package record, protocol, and installation identity before enabling host changes; it never copies root code from user-writable release files.
Upgrade and removal use the same trusted package channel.
Standalone archives cannot enable features requiring the helper until a trusted helper package is installed.
Source builds require the administrator to run a separate explicit host-helper install target from reviewed source; normal `codock setup` does not elevate or install that artifact.
First setup performs one administrator-authorized enrollment through a fixed helper bootstrap command, separate from the runtime socket.
The command accepts only a new installation ID, target local UID, and validated loopback CIDR inside `127.0.0.0/8`, displays all three before authorization, records them in a root-owned receipt, and refuses an existing installation or unauthorized replacement.
macOS uses Authorization Services or the signed installer authorization path; Linux invokes the fixed root-owned command through the platform's interactive administrator authorization mechanism.
The runtime helper starts only after enrollment and authorizes only the recorded UID through kernel peer credentials.
Changing the loopback CIDR requires all endpoint allocations to be released, receipt-verified helper unenrollment, and a new explicit administrator enrollment.

**Rationale**: A digest supplied beside a user-writable helper is not an independent trust root.
OS package verification binds installation to a trusted signing identity before root-owned files or services are created.
A secure runtime API still needs that installation provenance.
Explicit administrator enrollment prevents an unprivileged first caller from claiming a system helper silently.

**Alternatives considered**:

- Running `sudo codock setup` gives the entire CLI and project discovery path root authority.
- Copying a helper plus adjacent checksum from an unprivileged release directory lets an attacker replace both.
- Downloading the helper during setup breaks offline operation and introduces a network trust dependency.

## Local name resolution

**Decision**: Use `dev.test` and a managed `/etc/hosts` block for the first release.
The daemon computes the full desired record set.
For TCP endpoints, each desired record includes the opaque listener ID, public port, and transport that the helper may later bind.
The helper validates `.dev.test` names, approved loopback addresses, and endpoint listener metadata, then performs a locked, metadata-preserving, atomic replacement of only Codock's identified block and stores the complete authorization in its root-owned receipt.
Store root-owned receipts and operation hashes for recovery and uninstall.

**Rationale**: `.test` and its subdomains are reserved for testing, while `.local` belongs to multicast DNS.
Explicit hosts records work with normal client resolution and can map TCP hostnames to separate loopback addresses.
A desired-set reconciliation is easier to recover than incremental edits.

**Alternatives considered**:

- A local DNS server avoids repeated hosts updates but needs several Linux resolver integrations in the first release.
- Pre-registering names during setup cannot support projects and environments discovered later.
- Elevating every `up` and `down` breaks daily UX.

## Manifest parsing and schema

**Decision**: Decode `codock.yaml` into typed Go structures with `go.yaml.in/yaml/v3`, enable known-field checks, reject duplicate keys, and apply semantic validation after structural decoding.
Publish a hand-maintained JSON Schema Draft 2020-12 contract and test every fixture through both validators.

**Rationale**: The v1 manifest is small, strict, and stable enough that schema generation adds no value.
Compose service existence, global Docker names, external networks, and collision checks require semantic validation against the effective Compose model and durable state.

**Alternatives considered**:

- Untyped maps weaken unknown-field and error-path handling.
- JSON Schema alone cannot validate effective Compose semantics.

## Reconciliation and concurrency

**Decision**: Persist every accepted mutation as an ordered operation before external work.
Use one FIFO worker per environment with bounded global concurrency.
Each mutation carries a request ID, semantic fingerprint, requested desired state, and reserved generation.
The worker applies every accepted mutation in order; when an operation starts, it makes that operation's requested state the current desired generation, observes actual state, and reconciles to completion before starting the next queued mutation.
On restart, resume the running operation after observation and then continue the durable queue.
Internal duplicate reconcile wakeups may be coalesced, but accepted CLI mutations are never superseded.

**Rationale**: External operations cannot be made exactly-once across process crashes.
Observe-before-act reconciliation and durable generations make repeated commands safe.
Per-environment workers serialize related mutations without blocking unrelated projects.

**Alternatives considered**:

- An in-memory queue loses accepted work on crashes.
- A global mutation lock violates cross-environment concurrency requirements.
- Blind replay can duplicate or delete resources after an ambiguous failure.

## Compose project names and ordinary Compose data access

**Decision**: Use the ordinary effective Compose project name for the `main` environment when it is collision-free.
Reject a tracked Compose project-name conflict rather than silently changing `main` and breaking access to its default volumes.
For non-default environments, derive and persist a distinct Compose project name; expose that name through `codock ps --json` and operation JSON so the environment can be run with ordinary `docker compose -p <name>` and the original Compose files.

**Rationale**: Compose scopes default volumes by project name.
Keeping the normal name for `main` lets a project stopped by Codock read the same data through ordinary Compose.
Explicit `-p` remains a standard Compose escape hatch for non-default environments.

**Alternatives considered**:

- Prefixing every project name makes ordinary main-environment Compose create fresh volumes.
- Renaming volumes during uninstall is destructive and not reliably reversible.

## Moved or deleted project recovery

**Decision**: Extend `codock down` with `--project <slug>` for selecting a unique tracked identity without project discovery and `--forget` for releasing a stopped environment's retained identity and endpoint allocations.
When the source graph remains available, `--forget` first performs normal Compose down reconciliation.
When the root is missing, the daemon uses the Engine API only for this recovery path to stop and remove containers and networks whose current Compose and Codock labels match the durable installation, project, environment, and ownership tokens.
It preserves every volume in source-less recovery; `--volumes` requires an available, validated Compose graph and is rejected otherwise.
It removes verified active endpoint resources and generated artifacts, then prints the Compose project name needed to access retained data.
It refuses to forget an environment while cleanup is ambiguous and remains repeatable after interruption.
After successful release, the active environment is replaced by a minimal tombstone containing the prior identity, Compose project name, forget operation, ownership digest, and completion time.
Tombstones do not participate in active identity or hostname uniqueness and are retained for a bounded idempotency period.

**Rationale**: A moved or deleted project root cannot provide a manifest for normal discovery, but its retained identity would otherwise block the same project and environment at the new location forever.
Using the existing lifecycle command keeps cleanup explicit without adding a general garbage collector to this release.
The Engine fallback does not reconstruct or replace normal Compose behavior and cannot delete unlabeled or ambiguous resources.

**Alternatives considered**:

- Automatic retargeting cannot distinguish a move from a different project reusing the same slug.
- Deleting stale identity automatically risks removing active resources or losing the data access name.

## Environment-owned volume evidence

**Decision**: Before Compose can create an environment volume, persist a volume claim with a random ownership token and include that token plus installation and environment IDs in generated top-level volume labels.
After `up`, inspect the actual volume.
A pre-existing volume without the complete expected label set is retained as ambiguous and never eligible for `down --volumes`.
Deletion requires the durable claim, current matching labels, the expected Compose project and volume labels, and no external-volume or bind-mount classification.

**Rationale**: Precommitting the claim closes the crash window between volume creation and ownership persistence.
Matching labels distinguish newly created Codock environment volumes from adopted data with a colliding name.

**Alternatives considered**:

- Compose names alone are not ownership proof.
- Adding labels only after creation leaves an ambiguous crash window and may not be supported by the Docker resource.
- Deleting every non-external Compose volume can remove valuable pre-existing data.

## Platform lifecycle and private paths

**Decision**: Install the daemon as a macOS LaunchAgent or Linux systemd user service where available.
Keep `codock daemon run` as a foreground fallback.
Use XDG config, state, and runtime locations on Linux and Application Support plus a short user-private runtime path on macOS.
Private directories use mode `0700`; private files and sockets use mode `0600`; the process starts with `umask 077`.

**Rationale**: Native supervisors handle login startup, restart, and signals without a root daemon.
A foreground mode preserves support for systems without systemd user services.

**Alternatives considered**:

- Silent unsupervised CLI spawning creates orphan and singleton races.
- A system-wide multi-user daemon expands the access-control model beyond the release requirements.

## Test strategy

**Decision**: Use Go's test runner for unit, fuzz, integration, and end-to-end suites.
Use golden fixtures for generated files and CLI output, real `docker compose config` tests for merge behavior, and real Docker, PostgreSQL, Redis, HTTP streaming, process-restart, LAN-isolation, and platform tests for infrastructure guarantees.
Run the race detector and `govulncheck` in CI.

**Rationale**: Mocked Docker and socket tests cannot prove Codock's central behavior.
The release contract requires actual macOS and Linux validation, repeated recovery trials, and real database/cache isolation.

**Alternatives considered**:

- Mock-only tests are useful at package boundaries but cannot satisfy the constitution.
- Cross-compilation proves build portability, not runtime networking behavior.

## Deferred HTTPS

**Decision**: Do not create, trust, or store a local CA in this release.
Keep the HTTP gateway and resolver boundaries replaceable so HTTPS can be added through a later specification and ADR revision.

**Rationale**: The approved release contract advertises HTTP and explicitly defers trusted HTTPS.
Implementing CA trust now would expand privileged and security-sensitive scope without acceptance requirements.

**Alternatives considered**:

- Shipping untrusted HTTPS would worsen browser UX.
- Shipping a trusted CA now would contradict the defined release scope.

## Required validation spikes

These are implementation tasks, not unresolved planning choices.
A failed spike blocks dependent production work and requires the plan, specification, or ADR to be updated.

1. Verify `!override`, multiple files, profiles, fixed source mappings, and ephemeral loopback publication on every supported Compose release line.
2. Verify private-stream control-graph rendering and canonical lifecycle handoff for include, extends, profiles, interpolation, runtime paths, configs, secrets, and service environment files without persistent credentials or path reopening.
3. Verify arbitrary `127/8` binds on each supported Linux family and `/32` alias reconciliation on current and previous macOS releases.
4. Verify Docker Desktop and Linux Engine, including rootless mode, can publish and rediscover local ephemeral bindings after recreation and restart.
5. Verify the helper's package trust, administrator enrollment, peer authentication, descriptor passing, aliases, hosts-file transaction, interrupted setup, and uninstall recovery.
6. Verify Caddy host routing, streaming, request streaming, SSE, WebSockets, large uploads, and live route replacement.
7. Verify TCP half-close behavior with synthetic tests and real PostgreSQL and Redis clients.
8. Verify managed endpoints are unreachable through normal LAN addresses and test VPN or firewall conflicts as warnings unless independently confirmed.
9. Verify daemon, Docker, and container restart reconciliation restores stable endpoints within 30 seconds.

## Primary references

- [Go releases](https://go.dev/doc/devel/release)
- [Docker Compose config](https://docs.docker.com/reference/cli/docker/compose/config/)
- [Compose merge rules](https://docs.docker.com/reference/compose-file/merge/)
- [Docker contexts](https://docs.docker.com/engine/manage-resources/contexts/)
- [Docker port publishing](https://docs.docker.com/engine/network/port-publishing/)
- [Docker Desktop networking](https://docs.docker.com/desktop/features/networking/)
- [Caddy reverse proxy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)
- [Caddy API](https://caddyserver.com/docs/api)
- [SQLite WAL](https://sqlite.org/wal.html)
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite)
- [RFC 6761: Special-Use Domain Names](https://www.rfc-editor.org/rfc/rfc6761.html)
- [RFC 6762: Multicast DNS](https://www.rfc-editor.org/rfc/rfc6762.html)
- [Linux Unix sockets](https://man7.org/linux/man-pages/man7/unix.7.html)
- [Apple secure file operations](https://developer.apple.com/library/archive/documentation/Security/Conceptual/SecureCodingGuide/Articles/RaceConditions.html)
- [XDG Base Directory Specification](https://specifications.freedesktop.org/basedir-spec/latest/)
