<!--
Sync Impact Report
- Version change: unratified template -> 1.0.0
- Modified principles:
  - Placeholder principle set -> Core Product Principle: Names Over Ports
  - Placeholder principle set -> I. Stable Developer-Facing Interfaces
  - Placeholder principle set -> II. Docker Compose Compatibility, Not Reinvention
  - Placeholder principle set -> III. Non-Destructive Project Integration
  - Placeholder principle set -> IV. Isolation by Default
  - Placeholder principle set -> V. Local-Only and Least Privilege by Default
  - Placeholder principle set -> VI. Cross-Platform Correctness Is a Product Requirement
  - Placeholder principle set -> VII. Reconciliation Over Assumed State
  - Placeholder principle set -> VIII. Resource Ownership Must Be Explicit
  - Placeholder principle set -> IX. Failure Must Be Observable and Actionable
  - Placeholder principle set -> X. Real Integration Tests for Infrastructure Behavior
  - Placeholder principle set -> XI. Security Is a Design Constraint, Not a Cleanup Phase
  - Placeholder principle set -> XII. Simplicity Before Extensibility
  - Placeholder principle set -> XIII. Convention Over Configuration, Explicitness Over Magic
  - Placeholder principle set -> XIV. Internal and External Addressing Are Different Concerns
  - Placeholder principle set -> XV. Protocol Reality Must Drive Networking Design
  - Placeholder principle set -> XVI. Public Contracts Stable, Internals Replaceable
  - Placeholder principle set -> XVII. Data Safety Over Convenience
  - Placeholder principle set -> XVIII. Inspectability and Reversibility
- Added sections:
  - Engineering Quality Gates
  - Architecture Decision Records
  - Specification Discipline
  - Definition of Done
  - Constitutional Interpretation
  - Complete Governance rules
- Removed sections: none; template placeholders were replaced
- Follow-up TODOs: none
-->
# Codock Constitution

## Core Principles

### Core Product Principle: Names Over Ports

Codock exists to remove manual host-port management from local multi-project development.
Developers MUST address local services through stable, human-readable names rather than manually
allocated host ports.

This invariant governs all eighteen numbered principles below. It is not an additional numbered
principle and takes precedence when a numbered principle admits more than one interpretation.

For every supported protocol where this is technically feasible, multiple independent projects or
environments MUST be able to expose the same service on its canonical port at the same time. This is
a valid target experience:

```text
db.project-a.dev.test:5432
db.project-b.dev.test:5432
db.project-c.dev.test:5432
```

An implementation that instead requires developers to remember mappings such as these violates the
core product invariant:

```text
project-a -> 5432
project-b -> 5433
project-c -> 5434
```

Internal ephemeral ports, proxy bindings, container addresses, and other infrastructure details MAY
vary as long as each developer-facing endpoint remains stable. Any feature, architecture, or
simplification that compromises this principle MUST be rejected unless this constitution is first
amended through its governance process.

### I. Stable Developer-Facing Interfaces

Developer-facing endpoints MUST remain stable across normal infrastructure lifecycle events,
including container recreation, Docker-assigned port changes, daemon restart, Docker restart, and
environment reconciliation. Infrastructure implementation details MUST NOT leak into normal
developer workflows. Users MUST NOT need to inspect Docker-generated ephemeral ports to use a
Codock-managed service.

Codock SHOULD prefer deterministic, memorable conventions over generated identifiers when those
conventions remain unambiguous. Human-facing names and machine-facing resource identifiers MUST be
treated as separate concerns. This separation keeps disposable infrastructure from becoming part of
the user contract.

### II. Docker Compose Compatibility, Not Reinvention

Docker Compose MUST remain the authoritative definition of application services. Codock MUST be a
developer-experience and local orchestration layer on top of Docker Compose. It MUST NOT become an
alternative container runtime, an incomplete reimplementation of Docker Compose, or a
Kubernetes-like local orchestration platform.

Codock MUST preserve compatibility with ordinary Docker and Docker Compose workflows wherever
practical. Compatibility MAY be limited only when canonical Compose behavior conflicts with a
higher-priority constitutional guarantee or cannot provide a validated Codock capability. The
governing specification or ADR MUST identify the incompatibility, evidence, user impact, and rejected
compatible alternatives. Codock-managed containers MUST remain normal Docker containers inspectable
with standard Docker tooling. Codock MUST prefer canonical Docker Compose behavior and effective
Compose configuration over reproducing Compose semantics internally. A new abstraction MUST be
introduced only when Codock has a genuine responsibility that Docker Compose does not already handle
correctly, and that responsibility MUST be documented in the governing specification or ADR.

### III. Non-Destructive Project Integration

Codock MUST NOT silently or permanently rewrite user-owned application configuration merely to make
a project compatible with Codock. In normal operation, it MUST NOT silently mutate source-controlled
files such as:

```text
compose.yaml
compose.yml
docker-compose.yaml
docker-compose.yml
.env
```

Required runtime changes SHOULD be represented through generated configuration, overlays, runtime
metadata, or other reversible Codock-managed artifacts. Generated artifacts MUST be identifiable as
Codock-owned and SHOULD be inspectable for debugging.

A Codock-enabled project MUST retain an escape hatch: it MUST remain fundamentally usable as a
standard Docker Compose project without permanent dependence on Codock-specific mutations. This
protects project ownership and makes adoption reversible.

### IV. Isolation by Default

Projects and environments MUST be isolated unless sharing is explicitly requested. Two projects
using identical service names, internal ports, network names, default volume names, or container
images MUST normally coexist without conflict. Multiple environments of the same logical project,
including Git worktrees and feature branches, MUST be first-class use cases.

Codock MUST explicitly namespace resources under its control. It MUST detect user-defined global
Docker resources, such as explicit global container or volume names, when they threaten environment
isolation. Codock MUST NOT silently accept configuration that creates accidental cross-project data
sharing. Isolation prevents one environment from changing the behavior or data of another.

### V. Local-Only and Least Privilege by Default

Codock is a local development tool. Managed services MUST be exposed only to the local machine by
default. Codock MUST NOT expose databases, caches, APIs, development services, or infrastructure
listeners to a LAN through wildcard interfaces such as `0.0.0.0` unless a future feature explicitly
requests and clearly communicates that behavior. Host-facing managed endpoints MUST prefer loopback
bindings.

Codock MUST follow least privilege. The main daemon MUST NOT run as root, and daily operations MUST
NOT require elevated privileges unless an underlying operating-system capability makes elevation
unavoidable. Required privileged responsibility MUST be isolated to the smallest practical surface.
Privileged components MUST NOT accept arbitrary command execution or unnecessarily broad filesystem
access.

Docker socket access MUST be minimized and MUST NOT be propagated to unrelated components for
implementation convenience. These boundaries limit the effect of compromised project input or a
Codock component failure.

### VI. Cross-Platform Correctness Is a Product Requirement

macOS and Linux MUST both be treated as first-class supported platforms. An architecture MUST NOT be
considered valid solely because it works on one operating system. Networking assumptions MUST be
validated independently on macOS and Linux with their supported Docker environments.

Platform-specific behavior MUST be isolated behind clear boundaries where appropriate. Codock MUST
NOT claim a capability on a platform where the required behavior has not been validated. When a
feature cannot behave equivalently across supported platforms, the difference MUST be explicit,
documented, tested, and justified.

Codock MUST NOT adopt an unreliable or unmaintainable platform-specific hack merely to preserve
superficial parity. Actual support matters more than a uniform claim of support.

### VII. Reconciliation Over Assumed State

Codock MUST assume external state can drift. Containers can be recreated, ports can change, networks
can disappear, Docker can restart, the daemon can crash, and users can manipulate Docker resources
directly. Codock MUST distinguish desired state from observed actual state.

Long-lived infrastructure MUST be reconstructible or reconcilable from durable Codock state and
observable system state. Operations that manage persistent local infrastructure MUST be idempotent.
After recoverable failures or daemon restarts, Codock SHOULD repair state automatically instead of
requiring destructive `down` and `up` cycles. A daemon crash MUST NOT implicitly destroy running
development environments.

### VIII. Resource Ownership Must Be Explicit

Codock MUST distinguish resources it owns from resources owned by users or other tools. Managed
Docker resources SHOULD carry explicit ownership metadata, such as labels, wherever possible.
Managed host resources MUST have equivalent ownership boundaries.

Codock MUST NOT delete, rewrite, or garbage-collect a resource merely because its name resembles a
Codock naming convention. Every destructive operation MUST verify ownership before acting. Shared
global Codock infrastructure and project-specific infrastructure MUST have distinct lifecycle
semantics. Normal project shutdown MUST NOT destroy infrastructure needed by unrelated Codock
environments.

### IX. Failure Must Be Observable and Actionable

Codock MUST fail explicitly rather than silently degrading a critical guarantee. User-facing errors
SHOULD state:

1. what failed;
2. which project, environment, service, or endpoint is affected;
3. why it failed when the cause is known;
4. what the user can do next.

A generic error such as `invalid configuration` is unacceptable when Codock has enough information
to provide actionable context. Partial success MUST NOT be reported as complete success. A partially
functional environment MUST be represented as degraded or an equivalent explicit state, and Codock
MUST identify its failing resources.

Diagnostics are part of the product. Critical infrastructure features MUST expose enough state to
troubleshoot routing, name resolution, Docker integration, endpoint allocation, and reconciliation.

### X. Real Integration Tests for Infrastructure Behavior

Mock-based unit tests alone are insufficient for Codock's core functionality. Behavior that depends
materially on operating-system networking, Docker networking, Docker Compose semantics, port
publishing, local DNS or hosts resolution, TCP forwarding, HTTP routing, TLS trust, or process
lifecycle MUST have appropriate real integration or end-to-end validation.

Automated end-to-end tests MUST protect the central multi-project networking invariant. A canonical
acceptance scenario MUST run at least two independent environments that expose identical internal
service ports simultaneously and prove that stable Codock endpoints resolve to different services.
PostgreSQL MUST be a real protocol validation case for generic TCP behavior; synthetic TCP echo tests
alone are insufficient.

Cross-platform-sensitive behavior MUST be tested on every affected supported platform before it is
considered production-ready. These tests protect the guarantees that distinguish Codock from manual
port allocation.

### XI. Security Is a Design Constraint, Not a Cleanup Phase

Specifications and plans MUST consider security implications for features involving Docker daemon
access, local listeners, privileged operations, certificate authorities, filesystem mutation,
daemon control sockets, generated configuration, or project-controlled input. Project configuration
MUST be treated as potentially untrusted at system boundaries.

Codock MUST avoid shell injection and command-construction patterns that pass project-controlled
values through an unrestricted shell. State files, daemon sockets, private CA material, and other
sensitive local artifacts MUST use restrictive filesystem permissions appropriate to the platform.

Codock MUST NOT become a secrets manager without an explicit future architectural decision.
Credentials SHOULD NOT be persisted unless a feature explicitly requires persistence and includes a
security design for it.

### XII. Simplicity Before Extensibility

Codock MUST solve the validated local-development problem before building generalized extension
systems. It MUST NOT introduce plugin frameworks, distributed control planes, generic workflow
engines, Kubernetes-style resources, unnecessary internal services, or abstraction layers without a
demonstrated boundary and present requirement.

A small, cohesive architecture SHOULD be preferred over a theoretically universal one. New
abstractions MUST demonstrate a current need, not a hypothetical future use. Protocol-specific
behavior MAY use adapters where generic routing is insufficient, but Codock MUST NOT build a plugin
ecosystem merely because one might eventually be useful.

### XIII. Convention Over Configuration, Explicitness Over Magic

Codock SHOULD make common development environments work with minimal configuration. Stable
conventions SHOULD provide sensible defaults for project naming, environment naming, endpoint
naming, canonical ports, and generated resource names.

Inference MUST NOT silently guess when an incorrect result could be unsafe, ambiguous, or surprising.
Codock MAY suggest inferred configuration, but it MUST make ambiguity explicit when correctness or
security depends on the answer. Configuration SHOULD describe developer intent rather than internal
Docker plumbing.

### XIV. Internal and External Addressing Are Different Concerns

Codock MUST distinguish addresses used inside a Docker environment from addresses exposed to the
host. Containers SHOULD continue using ordinary Docker service discovery wherever possible:

```text
postgres:5432
redis:6379
api:8080
```

Host applications MAY use Codock-managed endpoints:

```text
db.project.dev.test:5432
redis.project.dev.test:6379
api.project.dev.test
```

Codock MUST NOT route container-to-container traffic through host-facing endpoints unless the
feature requires it. A future feature that injects external endpoint values into applications MUST
do so explicitly and MUST NOT silently rewrite application environment files.

### XV. Protocol Reality Must Drive Networking Design

Codock MUST NOT assume every protocol can be routed with HTTP semantics. HTTP and HTTPS MAY use
hostname-aware reverse routing. Generic TCP routing MUST account for the fact that the original DNS
hostname is generally unavailable once a connection reaches a shared IP address and port.

Protocol-specific capabilities MUST be based on verified protocol behavior. When a protocol carries
its own topology or advertised addresses, as some Kafka configurations do, Codock MUST model that
constraint explicitly rather than claim transparent generic support. Technical limitations MUST be
surfaced during specification and planning, before they become implementation surprises.

### XVI. Public Contracts Stable, Internals Replaceable

User-facing concepts and contracts SHOULD remain stable while implementation details remain
replaceable. Public concepts include project, environment, service, endpoint, stable hostname, and
canonical public port. Replaceable details include the state database technology, reverse proxy,
local resolver, ephemeral Docker host ports, and allocation algorithms.

Specifications and plans SHOULD NOT turn implementation choices into permanent product contracts
unless necessary. Architecture SHOULD preserve replaceable boundaries around components reasonably
expected to evolve. This allows internal improvement without breaking developer workflows.

### XVII. Data Safety Over Convenience

Codock MUST treat persistent developer data conservatively. Normal environment shutdown MUST NOT
delete persistent volumes or application data unless the user explicitly requests destructive
behavior. Any operation capable of deleting persistent data MUST make that intent explicit.

Garbage collection MUST distinguish stale Codock metadata from potentially valuable project data.
Automatic cleanup MUST prefer leaving a harmless orphan over deleting ambiguous user data.

### XVIII. Inspectability and Reversibility

Codock MUST remain understandable when something goes wrong. Important derived state SHOULD be
inspectable through supported diagnostics rather than requiring users to reverse engineer internal
files. Generated Compose configuration, endpoint mappings, routing state, and ownership information
SHOULD be inspectable.

Every system modification performed during installation or setup MUST have a corresponding removal
or reversal path. On explicit uninstall, Codock MUST restore the prior state of every observable,
Codock-owned machine modification except for project data the user chooses to preserve. An
unavoidable residual change MUST be reported with its cause and a manual recovery action.

## Engineering Quality Gates

Every implementation plan MUST include a Constitution Check before implementation begins. The check
MUST identify every constitution-sensitive area, including:

- networking behavior;
- privilege changes;
- source-file mutation;
- new persistent state;
- new externally visible contracts;
- cross-platform behavior;
- Docker resource ownership;
- destructive behavior.

A feature that triggers an ADR requirement in the Architecture Decision Records section MUST include
that ADR. A feature MUST NOT be marked complete when its required tests validate only mocked behavior
but its correctness depends on Docker or operating-system networking.

A feature affecting macOS or Linux behavior MUST state how both supported platforms are validated.
A feature adding destructive behavior MUST document ownership checks and recovery implications. A
feature adding privileged behavior MUST document why privilege is necessary and why a less
privileged design is insufficient.

Constitution compliance MUST be reevaluated when architecture changes materially during
implementation. A failed check MUST block implementation or completion until the design complies or
the constitution is amended through governance.

## Architecture Decision Records

Codock MUST maintain ADRs for architecturally significant decisions. An ADR is required when a
decision materially affects one or more of:

- core product invariants;
- networking architecture;
- persistent state;
- daemon architecture;
- Docker integration;
- local name resolution;
- HTTP or TCP routing strategy;
- security or privilege boundaries;
- supported platforms;
- public configuration contracts;
- long-term extensibility.

Every ADR MUST capture context, the decision, consequences, and meaningful alternatives considered.
It MUST explain why the selected approach satisfies this constitution.

An ADR that replaces an accepted ADR MUST identify the superseded record. When accepted ADRs conflict
and neither explicitly supersedes the other, the conflict MUST block dependent planning and
implementation until a superseding ADR or constitutional amendment resolves it.

An ADR MUST NOT bypass a constitutional requirement. If an architecture contradicts this
constitution, the constitution MUST be amended through governance before that architecture can be
accepted.

## Specification Discipline

Product specifications MUST primarily define user problems, user-visible behavior, product
requirements, acceptance criteria, edge cases, and constraints. They SHOULD avoid prematurely
locking implementation technology unless that technology is itself a product constraint.

Implementation plans MUST define architecture, technologies, component boundaries, storage,
networking implementation, interfaces, operational strategy, and test strategy. Tasks MUST derive
from an approved specification and implementation plan.

Implementation MUST NOT silently introduce behavior that contradicts the constitution, accepted
ADRs, approved specification, or approved plan. When implementation reveals an invalid assumption,
the appropriate upstream artifact MUST be updated instead of allowing code to become an
undocumented source of truth.

## Definition of Done

A Codock feature is not complete merely because it compiles or works in a manual test. Its
Constitution Check MUST evaluate each completion criterion below. A criterion applies when the
feature changes or depends on the concern it covers; every non-applicable result MUST state why the
feature neither changes nor depends on that concern. Completion MUST include every applicable item:

- implementation;
- automated tests;
- integration tests for external-system behavior;
- actionable error handling;
- appropriate diagnostics;
- cleanup and reversal behavior;
- security review of new boundaries;
- documented macOS and Linux validation for affected behavior;
- documentation updates;
- ADR creation or revision when architecture changes.

The central Names Over Ports invariant MUST remain protected by regression tests throughout the
project's lifetime. Missing required evidence blocks completion.

## Constitutional Interpretation

When requirements appear to conflict, they MUST be interpreted in this priority order:

```text
Developer-facing stable names over manual ports.
Correctness over convenience.
Data safety over destructive automation.
Isolation over accidental sharing.
Local-only exposure over broad accessibility.
Least privilege over implementation convenience.
Cross-platform correctness over OS-specific shortcuts.
Reconciliation over manual recovery.
Generated and reversible integration over source mutation.
Explicit behavior over unsafe magic.
Simple validated architecture over speculative extensibility.
```

No principle MAY be weakened merely to reduce implementation effort. If a technically unavoidable
platform or protocol limitation prevents compliance, the limitation MUST be documented explicitly,
supported by technical evidence, and escalated as a constitutional or product-design decision. It
MUST NOT be hidden as an implementation exception.

## Governance

This constitution is Codock's highest-level engineering and product governance document.
Specifications, implementation plans, task lists, ADRs, implementation, refactors, and architectural
decisions MUST comply with it. An ADR, specification, or plan is accepted or approved only when its
status is recorded in the repository through the project's normal maintainer review process.

When documents conflict, authority follows this order:

```text
Constitution
    |
    v
Accepted architectural decisions
    |
    v
Approved specification
    |
    v
Approved implementation plan
    |
    v
Tasks
    |
    v
Implementation
```

This hierarchy does not permit ADRs to contradict the constitution. A constitutional amendment MUST
come first.

Constitutional rules MUST use the normative terms `MUST`, `MUST NOT`, `SHOULD`, `SHOULD NOT`, and
`MAY` according to requirement strength. `MUST` and `MUST NOT` are unconditional requirements.
`SHOULD` and `SHOULD NOT` permit deviation only when the governing artifact records a specific
reason, consequences, and evidence that the deviation preserves higher-priority principles. `MAY`
denotes a permitted option. Rules MUST be clear enough to evaluate during planning and review.
Specifications, plans, and code reviews MUST verify applicable constitutional requirements;
unjustified noncompliance MUST block approval.

Every constitutional amendment MUST:

1. state the reason for the change;
2. identify affected principles;
3. assess compatibility with existing ADRs, specifications, plans, tasks, and implementation;
4. assign a semantic constitution version;
5. update dependent governance documentation when necessary.

An amendment becomes effective only when its review and approval by the project's maintainers are
recorded by merge into the repository's primary branch. The amendment MUST update the version and
last-amended date in this document in the same change. Ratification and amendment history MUST remain
available through version control.

Constitution versions MUST follow semantic versioning:

- **MAJOR**: removal or incompatible redefinition of a core principle or product invariant;
- **MINOR**: addition of a principle or materially expanded governance requirement;
- **PATCH**: clarification that does not materially change required behavior.

Every implementation plan MUST include a Constitution Check before implementation. Compliance MUST
be reevaluated whenever architecture changes materially during implementation. If compliance is
impossible because of a platform or protocol constraint, work MUST stop at the affected decision
until evidence is documented and the issue is resolved through product design or constitutional
amendment.

**Version**: 1.0.0 | **Ratified**: 2026-08-12 | **Last Amended**: 2026-08-12
