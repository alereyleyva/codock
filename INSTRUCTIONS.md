# Codock

Build **Codock**, a local developer-experience and orchestration tool for macOS and Linux that allows developers to run multiple Docker Compose projects simultaneously without manually managing port conflicts, container naming conflicts, local URLs, infrastructure endpoints, routing, or local service discovery.

This document should be treated as the **initial product and architecture source of truth**.

When an important implementation decision changes, contradicts, or materially extends what is described here, document the decision through an ADR.

The project name is:

```text
Codock
```

Use `codock` for the CLI executable unless a strong technical reason emerges to use something else.

---

# 1. Mission

Codock exists to make running multiple local Docker-based development environments feel as simple as running one.

A developer should not have to think about:

- which PostgreSQL instance is using which host port;
- which frontend is running on port 3000, 3001, or 3002;
- which Redis is on 6379 versus 6380;
- which ephemeral port Docker assigned;
- how to configure DataGrip, DBeaver, TablePlus, Postman, or a browser;
- container naming collisions;
- Compose project naming collisions;
- network collisions;
- manually editing `/etc/hosts`;
- manually configuring reverse proxies;
- manually generating local certificates.

Codock should absorb that complexity.

The desired mental model is:

```text
services have names
```

not:

```text
services have arbitrary host ports
```

The core product principle is:

> Developers should address local services by stable names, not by manually allocated ports.

---

# 2. Roles to assume while building Codock

When working on this project, act with the combined perspective of a:

- Principal Software Engineer;
- Staff Infrastructure Engineer;
- Systems Engineer;
- Networking Engineer;
- Developer Experience Engineer;
- Product Engineer;
- Security Engineer;
- QA Engineer;
- Technical Writer.

The objective is not to build a disposable proof of concept.

The objective is to establish the foundations of a robust local developer tool that could eventually be used daily across many projects and teams.

Prioritize, in order:

1. Developer experience.
2. Predictability.
3. Correctness.
4. macOS/Linux portability.
5. Security by default.
6. Compatibility with existing Docker Compose projects.
7. Minimal configuration.
8. Recoverability.
9. Observability and diagnosability.
10. Architectural simplicity.
11. Incremental extensibility.

Avoid unnecessary distributed-systems complexity.

Do not introduce Kubernetes to solve a local Docker Compose problem.

---

# 3. Problem statement

A developer frequently works on several projects in parallel.

Each project may contain services such as:

- frontend;
- API;
- workers;
- PostgreSQL;
- Redis;
- MySQL;
- MongoDB;
- Elasticsearch;
- internal HTTP services;
- TCP services;
- development tooling;
- administrative UIs;
- background services.

For example:

```text
project-a
├── frontend :3000
├── api      :8080
├── postgres :5432
└── redis    :6379

project-b
├── frontend :3000
├── api      :8080
├── postgres :5432
└── redis    :6379
```

Docker can run all of these containers simultaneously as long as they remain isolated inside Docker networks.

The conflict appears when ports are published to the host.

For example:

```yaml
ports:
  - "5432:5432"
```

Two projects cannot simultaneously bind:

```text
127.0.0.1:5432
```

The conventional workaround is manually allocating ports:

```text
project-a postgres -> 5432
project-b postgres -> 5433
project-c postgres -> 5434
```

This creates a poor developer experience.

The developer ends up needing to remember implementation details that have nothing to do with the application itself.

Codock must eliminate this class of problem.

---

# 4. Product vision

Codock should provide each exposed local service with an endpoint that is:

- stable;
- human-readable;
- deterministic;
- project-scoped;
- environment-scoped when necessary;
- independent from Docker's actual host port;
- local-only by default.

A developer should use endpoints such as:

```text
https://payments.dev.test
https://api.payments.dev.test
db.payments.dev.test:5432
redis.payments.dev.test:6379
```

while another project simultaneously exposes:

```text
https://catalog.dev.test
https://api.catalog.dev.test
db.catalog.dev.test:5432
redis.catalog.dev.test:6379
```

Both PostgreSQL instances should remain externally accessible on:

```text
5432
```

Both Redis instances should remain externally accessible on:

```text
6379
```

The developer must not need to know that Docker is internally using host ports such as:

```text
49173
49174
49175
```

Those numbers are implementation details and should be hidden.

---

# 5. Core UX principle

Codock should obey the following rule:

> Human-facing endpoints are stable.
> Infrastructure-facing bindings are disposable.

For example:

```text
db.payments.dev.test:5432
```

is stable.

Internally:

```text
127.0.0.1:49173
```

may change every time the PostgreSQL container is recreated.

Codock should reconcile the routing automatically.

---

# 6. Primary user stories

## 6.1 Run multiple projects simultaneously

```bash
cd ~/code/payments
codock up

cd ~/code/catalog
codock up
```

Both environments should run even if both Compose files define identical internal ports.

---

## 6.2 Access local frontend applications

```text
https://payments.dev.test
https://catalog.dev.test
```

---

## 6.3 Access APIs

```text
https://api.payments.dev.test
https://api.catalog.dev.test
```

---

## 6.4 Access PostgreSQL

```text
db.payments.dev.test:5432
db.catalog.dev.test:5432
```

---

## 6.5 Access Redis

```text
redis.payments.dev.test:6379
redis.catalog.dev.test:6379
```

---

## 6.6 Use external development tools

Codock endpoints must work with normal tools.

Examples:

- `psql`;
- `redis-cli`;
- DBeaver;
- DataGrip;
- TablePlus;
- RedisInsight;
- curl;
- browsers;
- Postman;
- Bruno;
- IDE database clients.

Example:

```bash
psql \
  -h db.payments.dev.test \
  -p 5432 \
  -U postgres
```

No Codock-specific network client should be required.

---

# 7. Multiple environments of the same project

Codock must support running several instances of the same logical project simultaneously.

Typical examples:

```text
payments/main
payments/feature-auth
payments/refactor-api
```

Possible endpoints:

```text
api.payments.dev.test
api.feature-auth.payments.dev.test
api.refactor-api.payments.dev.test
```

Database endpoints:

```text
db.payments.dev.test
db.feature-auth.payments.dev.test
db.refactor-api.payments.dev.test
```

This is important for:

- Git worktrees;
- feature branches;
- parallel debugging;
- reviewing pull requests;
- running old and new implementations side-by-side.

The environment identity should conceptually be:

```text
project + environment
```

It must not depend only on the absolute filesystem path.

---

# 8. Terminology

Use the following domain concepts consistently.

## Project

A logical software project.

Example:

```text
payments
```

## Environment

A running instance of a project.

Examples:

```text
main
feature-auth
pr-183
```

## Service

A service defined by Docker Compose.

Examples:

```text
frontend
api
postgres
redis
worker
```

## Endpoint

A host-accessible representation of a service.

Initial endpoint kinds:

```text
http
https
tcp
```

Potential future kind:

```text
udp
```

## Internal endpoint

An endpoint used inside the Docker environment.

Example:

```text
postgres:5432
```

## External endpoint

An endpoint exposed to the developer's host.

Example:

```text
db.payments.dev.test:5432
```

## Desired state

The resources that Codock believes should exist.

## Actual state

The resources currently observed in Docker and on the host.

## Reconciliation

The process of making actual state converge toward desired state.

---

# 9. Architectural principles

Codock must follow these principles.

## 9.1 Docker Compose remains the infrastructure definition

Do not reinvent Docker Compose.

Codock should augment it.

---

## 9.2 Avoid permanent mutation of project files

Codock should not silently rewrite:

```text
compose.yaml
docker-compose.yml
.env
```

Generated configuration should live in Codock-managed directories.

Compose modifications should be achieved through generated overrides.

---

## 9.3 Preserve project isolation

Each environment should receive a unique Docker Compose project name.

Examples:

```text
codock-payments-main
codock-payments-feature-auth
codock-catalog-main
```

---

## 9.4 Separate control plane and data plane

Control plane:

```text
CLI
daemon
state database
Docker reconciliation
DNS management
endpoint registry
allocation
configuration generation
```

Data plane:

```text
HTTP routing
TCP forwarding
Docker networks
listeners
```

---

## 9.5 Declarative desired state plus reconciliation

Codock must not assume that previously applied state still exists.

State can drift because of:

- Docker restarts;
- daemon crashes;
- container recreation;
- user intervention;
- laptop suspend/resume;
- Docker Desktop restarts;
- deleted networks;
- changed ephemeral ports.

The daemon should reconcile actual state back toward desired state.

This should be inspired by controller patterns, without turning Codock into Kubernetes.

---

# 10. High-level architecture

The initial architecture should look approximately like this:

```text
                         ┌─────────────────┐
                         │   Codock CLI    │
                         └────────┬────────┘
                                  │
                             Unix socket
                                  │
                         ┌────────▼────────┐
                         │  Codock Daemon  │
                         │                 │
                         │ Registry        │
                         │ Reconciler      │
                         │ Allocator       │
                         │ Resolver        │
                         │ Docker adapter  │
                         │ Proxy manager   │
                         └───┬─────────┬───┘
                             │         │
                     Docker API       │
                             │         │
                  ┌──────────▼───┐     │
                  │    Docker    │     │
                  │   Compose    │     │
                  └──────────────┘     │
                                      │
              ┌───────────────────────┼───────────────────────┐
              │                       │                       │
       ┌──────▼──────┐         ┌──────▼──────┐        ┌─────▼──────┐
       │ HTTP Router │         │ TCP Proxies │        │ DNS/Hosts  │
       └─────────────┘         └─────────────┘        └────────────┘
```

---

# 11. Implementation language

The primary implementation language should be **Go**, unless technical investigation uncovers a strong reason to choose something else.

Reasons:

- easy standalone binaries;
- strong networking primitives;
- native concurrency model;
- straightforward cross-compilation;
- good Docker ecosystem;
- fast startup;
- modest runtime footprint;
- mature tooling;
- excellent macOS/Linux support;
- no external runtime required.

The user should effectively install one primary binary.

---

# 12. Main components

Codock should initially consist of:

```text
codock
codock daemon
```

Whether the daemon is a separate executable or a subcommand/process mode can be decided through ADR.

Conceptually:

```text
CLI
+
persistent per-user daemon
```

---

# 13. CLI responsibilities

The CLI should:

- discover the current project;
- parse commands;
- load project-facing configuration where appropriate;
- communicate with the daemon;
- display results;
- expose machine-readable output;
- display actionable errors.

It should not own the long-lived networking lifecycle.

The CLI should remain relatively thin.

---

# 14. Daemon responsibilities

The daemon should:

- maintain environment state;
- maintain endpoint allocations;
- maintain TCP listeners;
- observe Docker lifecycle events;
- manage HTTP routing;
- manage local name resolution;
- generate Compose overrides;
- reconcile desired and actual state;
- detect drift;
- perform garbage collection;
- provide diagnostics.

Communication should happen through a Unix domain socket.

Do not expose an unnecessary localhost TCP control API.

---

# 15. HTTP and HTTPS routing

HTTP allows routing by hostname.

For example:

```text
api.payments.dev.test
api.catalog.dev.test
```

can both resolve to:

```text
127.0.0.1
```

and a single HTTP reverse proxy can route based on the requested hostname.

Conceptually:

```text
Browser
   |
   | https://api.payments.dev.test
   v
127.0.0.1:443
   |
   v
HTTP router
   |
   v
payments-api:8080
```

Codock should use one global HTTP/HTTPS router.

Do not implement a custom production-grade HTTP reverse proxy unless a strong reason appears.

Initial preferred option:

```text
Caddy
```

Evaluate alternatives through ADR.

---

# 16. Why generic TCP cannot use hostname routing alone

This is one of the fundamental architectural constraints and must be clearly documented.

For HTTP:

```text
Host: api.payments.dev.test
```

provides routing information after the connection reaches the reverse proxy.

Generic TCP protocols such as PostgreSQL do not provide a universal hostname-routing field at the transport level.

Therefore, if both:

```text
db.payments.dev.test
db.catalog.dev.test
```

resolve to:

```text
127.0.0.1
```

and both use:

```text
5432
```

then both connections arrive at exactly the same socket:

```text
127.0.0.1:5432
```

The operating system cannot distinguish them by DNS name.

Therefore Codock needs distinct IP addresses for generic TCP services that share the same canonical port.

This is a foundational architecture decision.

---

# 17. TCP endpoint strategy

Codock should expose TCP services through distinct loopback addresses.

Example:

```text
db.payments.dev.test
 -> 127.80.10.2
 -> port 5432

db.catalog.dev.test
 -> 127.80.11.2
 -> port 5432
```

Both services preserve:

```text
5432
```

because they bind to different local IP addresses.

Redis could similarly use:

```text
redis.payments.dev.test
 -> 127.80.10.3:6379

redis.catalog.dev.test
 -> 127.80.11.3:6379
```

---

# 18. Loopback address space

Reserve a configurable Codock-specific range within:

```text
127.0.0.0/8
```

Example initial candidate:

```text
127.80.0.0/16
```

The exact range should be confirmed through ADR and technical spikes.

Allocation requirements:

- persistent;
- collision-safe;
- stable across restarts;
- deterministic where practical;
- inspectable;
- reclaimable;
- configurable.

Example:

```text
payments/main/db
 -> 127.80.1.10

payments/main/redis
 -> 127.80.1.11

catalog/main/db
 -> 127.80.2.10

catalog/main/redis
 -> 127.80.2.11
```

---

# 19. IP allocation strategies

Evaluate at least two approaches.

## Strategy A — Logical range per environment

Example:

```text
payments/main -> 127.80.1.0/24
catalog/main  -> 127.80.2.0/24
```

Advantages:

- easy debugging;
- intuitive grouping;
- visually understandable.

Disadvantages:

- wastes address space;
- allocation logic slightly more structured.

## Strategy B — Global endpoint allocator

Example:

```text
127.80.0.10
127.80.0.11
127.80.0.12
```

Advantages:

- simple utilization;
- minimal waste.

Disadvantages:

- weaker human grouping.

Select via ADR.

---

# 20. Docker-side TCP publishing

Docker should not receive fixed globally conflicting host ports.

Instead, Codock should publish required TCP services to a dynamically selected host port bound only to loopback.

Conceptually:

```text
postgres:5432
 -> 127.0.0.1:49173
```

Then Codock provides the stable external layer:

```text
127.80.1.10:5432
 -> 127.0.0.1:49173
```

Full path:

```text
psql
 |
 | db.payments.dev.test:5432
 v
127.80.1.10:5432
 |
 v
Codock TCP proxy
 |
 v
127.0.0.1:49173
 |
 v
Docker
 |
 v
postgres:5432
```

If Docker later recreates the container and assigns:

```text
127.0.0.1:49281
```

Codock updates the forwarding target.

The developer-facing endpoint remains unchanged.

---

# 21. Never expose infrastructure to the LAN by default

This is a hard security requirement.

Do not publish development databases as:

```text
0.0.0.0:5432
```

when Codock manages them.

Prefer:

```text
127.0.0.1:<ephemeral-port>
```

and:

```text
127.x.x.x:<canonical-port>
```

All managed development services should remain local to the machine unless explicitly configured otherwise in a future feature.

---

# 22. Docker networks

Each Docker Compose environment should preserve its isolated private network.

Examples:

```text
codock-payments-main_default
codock-payments-feature-auth_default
codock-catalog-main_default
```

HTTP services that must be reachable from the global HTTP gateway may additionally join a Codock-managed shared network.

Example:

```text
codock-http
```

Only services that require HTTP gateway access should join this network.

Do not connect databases or arbitrary internal services to the HTTP gateway network.

Apply least privilege.

---

# 23. Local naming strategy

Default domain:

```text
dev.test
```

Main environment naming:

```text
<project>.dev.test
<endpoint>.<project>.dev.test
```

Examples:

```text
payments.dev.test
api.payments.dev.test
db.payments.dev.test
redis.payments.dev.test
```

Non-default environment:

```text
<environment>.<project>.dev.test
<endpoint>.<environment>.<project>.dev.test
```

Examples:

```text
feature-auth.payments.dev.test
api.feature-auth.payments.dev.test
db.feature-auth.payments.dev.test
```

Avoid `.local` as the default Codock domain.

---

# 24. Endpoint naming conventions

For an endpoint logically named:

```text
web
```

the default external HTTP hostname should be:

```text
<project>.dev.test
```

For other endpoints:

```text
<endpoint>.<project>.dev.test
```

For non-default environments:

```text
web
 -> <environment>.<project>.dev.test

api
 -> api.<environment>.<project>.dev.test

db
 -> db.<environment>.<project>.dev.test
```

Custom hostnames should be possible but uncommon.

Convention should handle the majority of cases.

---

# 25. Local DNS — MVP

The MVP may manage an explicit section inside:

```text
/etc/hosts
```

Example:

```text
# BEGIN CODOCK
127.0.0.1     payments.dev.test
127.0.0.1     api.payments.dev.test
127.80.1.10   db.payments.dev.test
127.80.1.11   redis.payments.dev.test

127.0.0.1     catalog.dev.test
127.0.0.1     api.catalog.dev.test
127.80.2.10   db.catalog.dev.test
# END CODOCK
```

Rules:

- never modify entries outside the Codock-managed section;
- updates must be idempotent;
- preserve file ownership and permissions;
- recover safely from interrupted writes;
- use temporary file + atomic replacement where appropriate;
- maintain enough state to uninstall cleanly.

---

# 26. Future DNS architecture

Do not tightly couple Codock to `/etc/hosts`.

Define an abstraction from the beginning.

Conceptually:

```go
type Resolver interface {
    Register(ctx context.Context, records []Record) error
    Unregister(ctx context.Context, ids []EndpointID) error
    Reconcile(ctx context.Context, desired []Record) error
}
```

Potential implementations:

```text
HostsFileResolver
LocalDNSResolver
```

A future local DNS resolver should enable:

- wildcard domains;
- dynamic environment names;
- fewer privileged writes;
- richer local service discovery.

---

# 27. HTTPS

Codock should eventually provide trusted local HTTPS.

Examples:

```text
https://payments.dev.test
https://api.payments.dev.test
```

This is important for:

- Secure cookies;
- OAuth callbacks;
- browser secure-context APIs;
- service workers;
- WebAuthn;
- reproducing production-like HTTPS behavior.

Use a local CA.

Potential commands:

```bash
codock trust
codock untrust
```

Trust operations must be explicit.

The local CA must never be treated as a public certificate authority.

---

# 28. Privileged operations

Daily Codock usage should not require `sudo`.

Potential privileged bootstrap operations:

- installing local DNS integration;
- updating `/etc/hosts`;
- installing the Codock local CA;
- configuring platform-specific helpers.

Daily commands such as:

```text
codock up
codock down
codock ps
codock logs
codock endpoint
codock restart
```

should operate as the current user.

Do not run the entire Codock daemon as root.

If a privileged helper becomes necessary, keep it extremely small and narrowly scoped.

---

# 29. Project manifest

Codock should use a small declarative project manifest.

Preferred filename candidate:

```text
codock.yaml
```

Use this unless an ADR establishes a better option.

Example:

```yaml
version: 1

project: payments

compose:
  files:
    - compose.yaml

endpoints:
  web:
    service: frontend
    kind: http
    target_port: 3000

  api:
    service: api
    kind: http
    target_port: 8080

  db:
    service: postgres
    kind: tcp
    target_port: 5432

  redis:
    service: redis
    kind: tcp
    target_port: 6379
```

---

# 30. Convention over configuration

The common case should require very little configuration.

This:

```yaml
version: 1

project: payments

endpoints:
  web:
    service: frontend
    kind: http
    target_port: 3000

  api:
    service: api
    kind: http
    target_port: 8080

  db:
    service: postgres
    kind: tcp
    target_port: 5432
```

should derive:

```text
web:
https://payments.dev.test

api:
https://api.payments.dev.test

db:
db.payments.dev.test:5432
```

For TCP endpoints:

```text
public_port = target_port
```

by default.

---

# 31. Extended manifest example

Codock may support a more explicit configuration:

```yaml
version: 1

project: payments

environment:
  auto_from_git: true

compose:
  files:
    - compose.yaml
    - compose.dev.yaml

endpoints:
  web:
    service: frontend
    kind: http
    target_port: 3000
    hostname: payments.dev.test

  api:
    service: api
    kind: http
    target_port: 8080

  db:
    service: postgres
    kind: tcp
    target_port: 5432
    public_port: 5432
    scheme: postgresql

  redis:
    service: redis
    kind: tcp
    target_port: 6379
    scheme: redis
```

---

# 32. Manifest schema

Version the schema from day one.

Example:

```yaml
version: 1
```

Provide a JSON Schema.

Validation should include:

- required fields;
- invalid ports;
- unsupported endpoint kinds;
- malformed hostnames;
- unknown referenced services;
- duplicate endpoints;
- naming collisions;
- invalid project slugs;
- unknown critical properties.

Error messages must be actionable.

Bad:

```text
invalid configuration
```

Good:

```text
Endpoint "db" references Compose service "postgres",
but no service named "postgres" exists.

Available services:
  - api
  - database
  - frontend

Did you mean "database"?
```

---

# 33. Project discovery

Running:

```bash
codock up
```

inside a subdirectory should search upward for:

```text
codock.yaml
```

Similar behavior exists in tools such as Git and Cargo.

Do not require users to run Codock exclusively from the repository root.

---

# 34. Compose discovery

If `compose.files` is omitted, inspect conventional files:

```text
compose.yaml
compose.yml
docker-compose.yaml
docker-compose.yml
```

When explicitly configured:

```yaml
compose:
  files:
    - compose.yaml
    - compose.dev.yaml
```

respect ordering and normal Compose semantics.

Do not reimplement Docker Compose parsing and merging unless unavoidable.

---

# 35. Canonical effective Compose configuration

Strongly consider using:

```bash
docker compose config
```

or an official Compose-compatible library as the source of effective Compose configuration.

Codock needs to understand:

- interpolation;
- multiple Compose files;
- extension fields;
- profiles;
- merge semantics;
- port definitions;
- networks;
- volumes.

Do not build an incomplete YAML interpretation layer when Compose itself can produce the canonical effective configuration.

Document this choice through ADR.

---

# 36. Generated Compose overrides

Codock should generate overrides in its own managed directory.

Example Linux path:

```text
$XDG_STATE_HOME/codock/generated/<environment-id>/compose.override.yaml
```

Conceptual macOS equivalent:

```text
~/Library/Application Support/Codock/generated/<environment-id>/compose.override.yaml
```

Generated overrides may:

- neutralize conflicting fixed host port mappings;
- publish TCP target ports through ephemeral host ports;
- connect HTTP services to the shared gateway network;
- add internal aliases;
- add Codock ownership labels;
- add lifecycle metadata.

Generated files must be inspectable.

Provide:

```bash
codock debug compose
```

---

# 37. Existing Compose port mappings

Suppose a project contains:

```yaml
services:
  postgres:
    ports:
      - "5432:5432"
```

Codock should be able to produce an effective configuration where the fixed host binding is removed or replaced without editing the source file.

The target port:

```text
5432
```

must remain known.

The actual host binding should become Codock-managed.

Investigate modern Docker Compose override semantics carefully.

Cover this behavior with integration tests.

---

# 38. Compose project names

Every environment receives an explicit Compose project name.

Example:

```text
codock-payments-main
codock-payments-feature-auth
codock-catalog-main
```

Slugging and hashing rules should ensure:

- valid Compose names;
- manageable lengths;
- minimal collisions;
- deterministic reconstruction.

---

# 39. Explicit `container_name`

Compose configurations such as:

```yaml
services:
  db:
    container_name: postgres
```

can prevent multiple environments from running simultaneously.

Codock must detect this.

Default behavior should initially be an error when it materially breaks isolation.

Example:

```text
Service "db" declares container_name: postgres.

Explicit container names prevent multiple isolated environments
from running simultaneously.

Remove container_name before using Codock with parallel environments.
```

Do not silently rewrite it.

---

# 40. Explicit global volume names

Detect configurations such as:

```yaml
volumes:
  database:
    name: shared-postgres-data
```

This can cause environments to share storage unintentionally.

Codock should warn or fail depending on severity.

Allow an explicit mechanism to acknowledge intentional shared volumes in the future.

---

# 41. Host networking

Do not support:

```yaml
network_mode: host
```

in the MVP.

Detect it.

Explain clearly:

```text
Host networking bypasses Docker network isolation and reintroduces
the host-level port conflicts Codock is designed to avoid.
```

---

# 42. Environment identity

Conceptually:

```text
Project:
payments

Environment:
main
```

Internal identity must not rely solely on:

```text
/path/to/repository
```

Potential inputs:

```text
project slug
environment slug
optional namespace
```

A stable internal ID can then be generated or stored.

---

# 43. Environment detection

Suggested precedence:

1. explicit CLI environment;
2. explicit project configuration;
3. current Git branch/worktree;
4. `main`.

Example:

```bash
codock up --env feature-auth
```

must always win over automatic detection.

Git should be an optional convenience, not a hard dependency.

---

# 44. Git integration

Codock may detect the current Git branch automatically.

For:

```text
feature/USER-123_new-login
```

generate a DNS-safe slug such as:

```text
feature-user-123-new-login
```

Handle collisions deterministically.

Configuration should permit disabling Git-derived environment names.

Example:

```yaml
environment:
  auto_from_git: false
```

---

# 45. Git worktrees

Git worktrees must be supported.

Do not assume `.git` is always a directory.

Use proper Git discovery mechanisms.

Two worktrees of the same project should be able to run simultaneously.

---

# 46. Slug rules

Project, environment, and endpoint slugs should generally use:

```text
a-z
0-9
-
```

Rules:

- lowercase;
- no leading `-`;
- no trailing `-`;
- collapse repeated separators;
- enforce DNS label limits;
- preserve deterministic behavior.

---

# 47. Initial CLI

Design the following command surface:

```bash
codock init
codock setup
codock up
codock down
codock stop
codock start
codock restart
codock ps
codock status
codock logs
codock exec
codock endpoint
codock open
codock doctor
codock gc
codock trust
codock untrust
codock config
codock debug
codock version
```

Not all commands need to ship in the first vertical slice.

---

# 48. `codock init`

Responsibilities:

1. detect Docker Compose;
2. inspect effective Compose services;
3. inspect service ports;
4. suggest possible endpoints;
5. generate a minimal `codock.yaml`;
6. never overwrite an existing manifest without explicit permission.

Example:

```text
Detected Docker Compose services:

  frontend   3000/tcp
  api        8080/tcp
  postgres   5432/tcp
  redis      6379/tcp

Suggested endpoints:

  web        frontend:3000    HTTP
  api        api:8080         HTTP
  db         postgres:5432    TCP
  redis      redis:6379       TCP
```

Codock may make suggestions based on common ports.

It must not silently classify ambiguous services without giving the user control.

---

# 49. `codock setup`

Should eventually:

- check Docker availability;
- configure Codock runtime directories;
- configure local name resolution;
- create the shared Docker network;
- configure HTTP gateway;
- install or start daemon;
- optionally configure local HTTPS trust;
- validate loopback functionality.

It must be idempotent.

---

# 50. `codock up`

Expected sequence:

1. discover project;
2. load manifest;
3. determine environment;
4. validate project configuration;
5. inspect effective Compose configuration;
6. acquire environment lock;
7. communicate with daemon;
8. calculate desired state;
9. allocate endpoints;
10. generate Compose override;
11. ensure shared infrastructure exists;
12. run Docker Compose;
13. inspect resulting containers and host bindings;
14. configure HTTP routes;
15. configure TCP proxies;
16. configure local name resolution;
17. verify basic reachability;
18. persist state;
19. release lock;
20. show user-facing endpoints.

Example output:

```text
Environment payments/main is ready

SERVICE     TYPE      ENDPOINT
web         HTTPS     https://payments.dev.test
api         HTTPS     https://api.payments.dev.test
db          TCP       db.payments.dev.test:5432
redis       TCP       redis.payments.dev.test:6379
```

---

# 51. `codock down`

Default behavior:

- stop and remove Compose containers;
- remove HTTP routes;
- remove active TCP listeners;
- remove DNS records;
- mark or release endpoint allocations according to allocation policy;
- preserve volumes.

Explicit data deletion:

```bash
codock down --volumes
```

Never delete persistent data implicitly.

---

# 52. `codock stop` and `codock start`

`stop` should preserve environment configuration and Docker resources when possible.

`start` should restore containers and reconcile routes.

Difference from `down` must be clearly documented.

---

# 53. `codock ps`

Example:

```text
PROJECT    ENVIRONMENT       SERVICE    STATUS     ENDPOINT
payments   main              web        running    https://payments.dev.test
payments   main              db         running    db.payments.dev.test:5432
payments   feature-auth      api        running    https://api.feature-auth.payments.dev.test
catalog    main              db         running    db.catalog.dev.test:5432
```

Potential filters:

```bash
codock ps --project payments
codock ps --env feature-auth
codock ps --json
```

---

# 54. `codock endpoint`

Examples:

```bash
codock endpoint db
```

Output:

```text
db.payments.dev.test:5432
```

Formats:

```bash
codock endpoint db --format address
codock endpoint db --format url
codock endpoint db --format json
codock endpoint db --format env
```

Example JSON:

```json
{
  "name": "db",
  "kind": "tcp",
  "host": "db.payments.dev.test",
  "port": 5432,
  "scheme": "postgresql"
}
```

---

# 55. `codock open`

Examples:

```bash
codock open
codock open web
codock open api
```

Open browser-compatible endpoints.

Do not try to open PostgreSQL in a browser.

Future service adapters may integrate with desktop tools, but this is not necessary initially.

---

# 56. `codock logs`

Examples:

```bash
codock logs
codock logs api
codock logs --follow api
```

Prefer Compose-compatible expectations.

---

# 57. `codock exec`

Examples:

```bash
codock exec api sh
codock exec db psql -U postgres
```

Resolve project/environment automatically.

---

# 58. `codock doctor`

This is a first-class product feature.

Diagnostics should include:

- supported OS;
- CPU architecture;
- Docker CLI;
- Docker Engine;
- Docker Compose version;
- current Docker context;
- daemon availability;
- daemon API compatibility;
- Unix socket permissions;
- loopback CIDR availability;
- ability to bind multiple loopback addresses;
- local resolver state;
- `/etc/hosts` managed block;
- local CA status;
- HTTP gateway status;
- ports 80 and 443;
- shared Docker network;
- TCP forwarding;
- stale resources;
- rootless Docker;
- likely VPN conflicts.

Example:

```text
Docker Engine        OK
Docker Compose       OK  2.x
Codock daemon        OK
Loopback range       OK  127.80.0.0/16
Local resolution     OK
HTTPS CA             OK
HTTP gateway         OK
TCP forwarding       OK

No problems detected.
```

Failures must include remediation.

---

# 59. `codock gc`

Detect:

- deleted project paths;
- missing Docker containers;
- orphaned HTTP routes;
- orphaned TCP proxies;
- orphaned DNS records;
- orphaned generated Compose overrides;
- stale IP allocations;
- stale Codock-managed Docker resources.

Default:

```bash
codock gc
```

should show a plan.

Destructive action:

```bash
codock gc --apply
```

Avoid automatic destructive garbage collection without visibility.

---

# 60. Machine-readable output

Important commands should support:

```text
--json
```

Conventions:

```text
stdout -> primary command result
stderr -> logs, diagnostics, errors
```

When `--json` is active, do not mix human progress output into stdout.

---

# 61. Daemon transport

Use a versioned protocol over a Unix socket.

Candidates:

- HTTP over Unix socket;
- ConnectRPC;
- gRPC.

Choose through ADR.

Prefer simplicity and debuggability.

Conceptual API:

```text
GET  /v1/status
GET  /v1/environments
GET  /v1/endpoints
POST /v1/environments/up
POST /v1/environments/down
POST /v1/reconcile
GET  /v1/events
```

---

# 62. CLI/daemon version negotiation

CLI and daemon may temporarily differ during upgrades.

Perform a handshake containing:

```text
CLI version
daemon version
protocol version
```

If incompatible:

```text
Codock daemon protocol version 2 is incompatible with CLI protocol version 1.

Restart the Codock daemon after upgrading.
```

Do not fail with obscure transport errors.

---

# 63. State persistence

Evaluate:

```text
SQLite
bbolt
structured JSON
```

Initial recommendation:

```text
SQLite
```

Reasons:

- transactions;
- durability;
- migrations;
- easy inspection;
- relational state model;
- easy debugging;
- mature Go ecosystem.

Document final choice through ADR.

---

# 64. Initial data model

Conceptual tables:

```text
projects
environments
services
endpoints
ip_allocations
proxy_bindings
docker_resources
operations
schema_migrations
```

Conceptual entities:

```text
Project
- id
- slug
- root_path
- created_at
- updated_at

Environment
- id
- project_id
- name
- compose_project_name
- state
- created_at
- updated_at

Endpoint
- id
- environment_id
- logical_name
- service_name
- kind
- hostname
- public_ip
- public_port
- target_port
- docker_host_ip
- docker_host_port
- state
```

---

# 65. State machines

Avoid simplistic booleans.

Environment state:

```text
unknown
starting
running
degraded
stopping
stopped
error
```

Endpoint state:

```text
pending
active
unhealthy
orphaned
error
```

Operation state:

```text
pending
running
succeeded
failed
partially_applied
```

---

# 66. Reconciler

The daemon should reconcile on:

- startup;
- successful mutations;
- failed mutations;
- Docker lifecycle events;
- periodic safety interval.

Conceptually:

```text
desired = store.desiredState()
actual = inspectDockerAndHost()

diff = compare(desired, actual)

apply(diff)
```

Operations must be idempotent wherever possible.

---

# 67. Docker events

Observe relevant Docker events such as:

```text
start
stop
die
destroy
create
network connect
network disconnect
```

If a database container is recreated:

Before:

```text
db.payments.dev.test:5432
 -> 127.80.1.10:5432
 -> 127.0.0.1:49173
```

After recreation:

```text
db.payments.dev.test:5432
 -> 127.80.1.10:5432
 -> 127.0.0.1:49281
```

The developer-facing endpoint must remain unchanged.

---

# 68. TCP proxy implementation

Implement a lightweight but robust TCP forwarding layer.

Requirements:

- bind on specific loopback IP;
- graceful shutdown;
- context cancellation;
- bidirectional streaming;
- no full buffering of connections;
- proper half-close behavior where possible;
- useful errors;
- active connection tracking;
- configurable dial timeout;
- safe concurrent lifecycle operations.

Typical implementation pattern:

```text
Accept
↓
dial upstream
↓
bidirectional io.Copy
↓
half-close
↓
cleanup
```

Evaluate:

```text
CloseWrite
CloseRead
```

behavior carefully.

---

# 69. TCP health semantics

Distinguish between:

```text
listener exists
upstream TCP target reachable
application protocol healthy
```

The generic MVP only needs to guarantee upstream TCP reachability.

Protocol-specific adapters may add stronger checks later.

---

# 70. HTTP router requirements

HTTP endpoints should support:

- HTTP/1.1;
- HTTP/2 where practical;
- WebSockets;
- Server-Sent Events;
- streaming requests;
- streaming responses;
- large uploads;
- preserved client headers where appropriate.

Routing model:

```text
hostname
 -> Compose environment
 -> service
 -> target port
```

Example:

```text
api.payments.dev.test
 -> codock-payments-main
 -> api
 -> 8080
```

---

# 71. HTTP gateway deployment

Evaluate whether the HTTP gateway should run as:

```text
Docker container
```

or:

```text
native process
```

Document through ADR.

Important considerations:

- access to Docker networks;
- 80/443 bindings;
- macOS Docker Desktop;
- Linux networking;
- lifecycle;
- security;
- operational simplicity;
- local certificate management.

---

# 72. Do not unnecessarily expose the Docker socket

Avoid designs where the reverse proxy itself receives unrestricted access to Docker.

Codock already knows the desired routing state.

Prefer Codock controlling the router directly instead of allowing the router to discover arbitrary containers through a privileged Docker socket.

---

# 73. Internal versus external endpoints

Codock must explicitly model both views.

Inside Docker:

```text
postgres:5432
redis:6379
api:8080
```

From the host:

```text
db.payments.dev.test:5432
redis.payments.dev.test:6379
https://api.payments.dev.test
```

Do not force containers to reach services through host-facing Codock endpoints unless explicitly required.

---

# 74. Environment injection

Do not automatically rewrite project `.env` files.

Future functionality may allow declarative injection.

Example:

```yaml
inject:
  frontend:
    PUBLIC_API_URL:
      endpoint: api
      format: url
```

This could produce an effective environment variable without mutating source files.

Keep this out of the MVP unless needed.

---

# 75. Service adapters

The core TCP solution must work generically.

However, some protocols may need specialized behavior.

Design an adapter extension point.

Conceptually:

```go
type ServiceAdapter interface {
    Detect(service ComposeService) bool
    Validate(config EndpointConfig) error
    ConnectionInfo(endpoint Endpoint) ConnectionInfo
    HealthCheck(ctx context.Context, endpoint Endpoint) error
}
```

Potential adapters:

```text
PostgreSQL
Redis
MySQL
MongoDB
Kafka
```

Do not build a plugin system before real extension pressure exists.

---

# 76. PostgreSQL

PostgreSQL is the primary TCP validation target.

Critical acceptance test:

```bash
psql -h db.project-a.dev.test -p 5432
psql -h db.project-b.dev.test -p 5432
```

Both must work simultaneously.

Both must connect to different databases.

---

# 77. Redis

Second TCP target.

Critical test:

```bash
redis-cli -h redis.project-a.dev.test -p 6379
redis-cli -h redis.project-b.dev.test -p 6379
```

Both must work simultaneously.

---

# 78. MySQL

Validate after PostgreSQL and Redis.

Expected endpoint:

```text
db.project.dev.test:3306
```

if configured that way.

---

# 79. MongoDB

Should work through generic TCP forwarding in straightforward single-node development setups.

Do not make strong claims about complex replica-set behavior without testing.

---

# 80. Kafka

Treat Kafka as an explicit special case.

Kafka can advertise broker addresses to clients.

A transparent TCP forward alone may therefore be insufficient.

Do not claim generic Kafka support.

Design a Kafka-specific adapter later if useful.

---

# 81. UDP

Outside the MVP.

The domain model should remain capable of adding:

```yaml
kind: udp
```

later without major redesign.

---

# 82. Security requirements

Default security behavior:

- listen only on loopback;
- never expose managed services to LAN by default;
- minimize Docker socket exposure;
- minimize privileged operations;
- validate hostnames;
- validate ports;
- sanitize generated configuration;
- do not shell-expand untrusted manifest values;
- avoid command injection;
- protect daemon socket;
- protect state files;
- avoid storing credentials;
- securely handle local CA material;
- clearly track resource ownership.

---

# 83. Docker access

Codock needs to support modern Docker environments.

Do not hardcode only:

```text
/var/run/docker.sock
```

Respect relevant Docker mechanisms such as:

```text
DOCKER_HOST
DOCKER_CONTEXT
```

where applicable.

Support Docker Desktop on macOS.

Investigate rootless Docker on Linux.

---

# 84. Rootless Docker

Investigate compatibility.

`codock doctor` should detect when rootless mode affects:

- port publishing;
- network behavior;
- permissions;
- shared gateway operation.

Fail with clear diagnostics when a required capability is unavailable.

---

# 85. macOS support

Initial support:

```text
darwin/amd64
darwin/arm64
```

Primary runtime target:

```text
Docker Desktop
```

Consider:

- Docker Desktop VM boundary;
- loopback behavior;
- host-to-container forwarding;
- LaunchAgent;
- Keychain/System trust;
- macOS application data paths.

Do not assume Linux networking behavior applies identically.

---

# 86. Linux support

Target mainstream modern distributions.

Prioritize:

```text
Ubuntu
Debian
Fedora
Arch Linux
```

Avoid making the core depend on systemd.

A systemd user service may be supported as a platform integration.

Respect XDG directories.

---

# 87. Daemon lifecycle

Evaluate two models.

## Model A

CLI automatically starts the daemon when unavailable.

```text
CLI
↓
connect
↓
daemon missing
↓
start daemon
↓
retry
```

## Model B

Daemon is installed as a persistent user service.

Preferred developer experience likely combines both:

- installed user service when available;
- safe automatic startup fallback.

Document via ADR.

---

# 88. Crash recovery

If the daemon crashes:

- Docker containers should remain running;
- persisted desired state should remain intact.

When daemon restarts:

1. load state DB;
2. inspect Docker;
3. inspect listeners;
4. inspect HTTP gateway;
5. inspect managed DNS state;
6. rebuild missing proxies;
7. update changed upstream bindings;
8. mark irrecoverable environments degraded.

Users should not need to manually perform:

```bash
codock down
codock up
```

after a daemon crash.

---

# 89. Partial failure handling

Example:

```text
Compose successfully started.
DNS records were applied.
TCP listener failed.
```

Codock must not silently claim success.

Possible result:

```text
Environment payments/main is degraded.

API:
  available

Database:
  unavailable

Reason:
  127.80.1.10:5432 is already in use.
```

Operations should either:

- safely roll back;
- or record a degraded state with clear remediation.

---

# 90. Concurrency

Multiple CLI operations may occur concurrently.

Example:

```text
terminal 1:
codock up project-a

terminal 2:
codock up project-b
```

This should work.

Use locks where necessary.

Preferred lock granularity:

```text
environment
```

Avoid serializing the entire Codock daemon unnecessarily.

Operations on the same environment must not corrupt state.

---

# 91. Logging

Use structured logs internally.

Useful fields:

```text
component
project
environment
environment_id
service
endpoint
operation_id
duration
error
```

CLI normal output should remain concise.

Debug mode:

```bash
codock --debug up
```

Daemon logs should have basic rotation.

---

# 92. Telemetry

No remote telemetry is required for the MVP.

Do not make core functionality depend on analytics.

If telemetry is introduced later:

- define explicit policy;
- avoid project source data;
- avoid secrets;
- respect privacy;
- document behavior.

---

# 93. Local metrics

Potential internal metrics:

```text
running environments
active endpoints
active TCP listeners
active TCP connections
reconciliation duration
reconciliation failures
Docker event lag
```

A Prometheus endpoint is not required in the MVP.

---

# 94. Error model

Use typed or classifiable errors.

Examples:

```text
ErrDockerUnavailable
ErrDockerComposeUnsupported
ErrManifestInvalid
ErrComposeServiceMissing
ErrEndpointConflict
ErrLoopbackBindFailed
ErrResolverUpdateFailed
ErrGatewayUnavailable
ErrDaemonProtocolMismatch
```

Separate internal causes from user-facing messages.

Do not show stack traces by default.

---

# 95. Error UX

Every user-facing error should ideally explain:

1. what failed;
2. which resource failed;
3. why it failed;
4. how to investigate or remediate.

Example:

```text
Could not expose db.payments.dev.test:5432.

127.80.1.10:5432 is already in use by another process.

Run:

  codock doctor

to identify the conflicting listener.
```

---

# 96. Global configuration

Support user-level configuration.

Conceptual example:

```yaml
domain: dev.test

network:
  loopback_cidr: 127.80.0.0/16

https:
  enabled: true

docker:
  context: default
```

Suggested precedence:

```text
CLI flags
>
environment variables
>
project config
>
user config
>
defaults
```

Document exact precedence.

---

# 97. Configuration paths

Linux:

Prefer:

```text
XDG_CONFIG_HOME
XDG_DATA_HOME
XDG_STATE_HOME
XDG_RUNTIME_DIR
```

with sensible fallbacks.

macOS:

Use appropriate locations under:

```text
~/Library/Application Support/Codock
~/Library/Logs/Codock
```

Abstract path handling by platform.

---

# 98. Runtime socket

Use a per-user Unix socket.

Linux conceptual example:

```text
$XDG_RUNTIME_DIR/codock/codock.sock
```

Fallback to a secure user-owned runtime location.

Socket permissions should allow access only to the owning user.

---

# 99. Lockfiles

Never use insecure world-writable lock files such as:

```text
/tmp/codock.lock
```

without ownership protections.

Prefer a user-owned runtime directory.

---

# 100. Resource ownership

All Docker resources created or managed by Codock should contain labels.

Conceptually:

```text
dev.codock.managed=true
dev.codock.resource-type=environment
dev.codock.project-id=<id>
dev.codock.environment-id=<id>
dev.codock.schema-version=1
```

Do not rely only on resource names.

Before deleting resources, verify ownership metadata.

---

# 101. Shared HTTP network ownership

The global HTTP network should be Codock-managed.

Example name:

```text
codock-http
```

Exact name may change.

Do not remove it during normal `codock down`.

It belongs to Codock's shared infrastructure.

---

# 102. Gateway ownership

The global HTTP gateway should survive between projects.

Normal project shutdown should remove routes, not destroy the global gateway.

Gateway teardown belongs to:

```text
codock uninstall
```

or explicit repair/reinstallation.

---

# 103. Gateway configuration reconciliation

Prefer generating gateway desired state from Codock state rather than relying on unrecoverable incremental mutations.

After a daemon restart:

```text
desired routes
↓
rebuild/reconcile gateway routes
```

This is easier to reason about than assuming previous mutations succeeded forever.

---

# 104. Resolver reconciliation

Use the same model for name resolution.

Compute:

```text
desired managed DNS records
```

and reconcile them against:

```text
actual Codock-managed records
```

For `/etc/hosts`, rewrite only the managed block.

---

# 105. IP allocator API

Conceptual interface:

```go
type EndpointAllocator interface {
    Allocate(
        ctx context.Context,
        environmentID EnvironmentID,
        endpointID EndpointID,
    ) (netip.Addr, error)

    Release(
        ctx context.Context,
        endpointID EndpointID,
    ) error

    Reconcile(ctx context.Context) error
}
```

Persist allocations.

Before assigning an IP, detect whether it is unexpectedly occupied.

---

# 106. Port 80 and 443 conflicts

Codock should detect when:

```text
127.0.0.1:80
127.0.0.1:443
```

cannot be acquired.

Do not silently switch to:

```text
8080
8443
```

while still pretending standard URLs work.

Provide clear diagnosis.

Configurable alternatives can exist later.

---

# 107. Local certificate architecture

Requirements:

- local CA generated or managed by Codock;
- private key stored securely;
- trust installation explicit;
- support untrust/remove;
- gateway certificates generated automatically;
- no external network required.

Document platform-specific trust behavior.

---

# 108. Secrets

Codock is not a secrets manager.

Do not copy database passwords into Codock state unless absolutely necessary.

Connection URLs should avoid embedding credentials by default.

Example:

```text
postgresql://db.payments.dev.test:5432
```

rather than:

```text
postgresql://postgres:secret@db.payments.dev.test:5432
```

---

# 109. Connection metadata

An endpoint may declare:

```yaml
scheme: postgresql
```

Then:

```bash
codock endpoint db --format url
```

may return:

```text
postgresql://db.payments.dev.test:5432
```

Future service adapters may support richer connection info.

---

# 110. PostgreSQL service files

Potential future enhancement:

Codock may generate or integrate with:

```text
.pg_service.conf
```

so a developer could use:

```bash
psql service=payments
```

This is optional and should not be part of the core architecture.

---

# 111. Go package structure

Initial repository layout should remain understandable.

Example:

```text
cmd/
  codock/
  codockd/

internal/
  app/
  cli/
  daemon/
  domain/
  config/
  compose/
  docker/
  runtime/
  endpoint/
  allocator/
  proxy/
    tcp/
    http/
  resolver/
  state/
  reconcile/
  diagnostics/
  platform/
    darwin/
    linux/
  logging/

docs/
  adr/

test/
  fixtures/
```

Avoid a large `pkg/` tree unless true reusable public packages emerge.

---

# 112. Domain boundaries

The core domain should not directly depend everywhere on the Docker SDK.

Define meaningful boundaries.

Example:

```go
type Runtime interface {
    Up(...)
    Down(...)
    Inspect(...)
    Events(...)
}
```

Docker implementation:

```text
DockerRuntime
```

Do not abstract every function merely for abstraction's sake.

Interfaces should represent real architectural boundaries.

---

# 113. Important interfaces

Possible boundaries:

```go
type Runtime interface {}
type Resolver interface {}
type ProxyManager interface {}
type EndpointAllocator interface {}
type StateStore interface {}
type CertificateManager interface {}
type ComposeRenderer interface {}
```

Keep interfaces small and consumer-oriented.

---

# 114. Dependency injection

Use explicit constructors.

Example:

```go
func NewReconciler(
    store StateStore,
    runtime Runtime,
    resolver Resolver,
    proxies ProxyManager,
) *Reconciler
```

Avoid global service locators.

Avoid unnecessary dependency injection frameworks.

---

# 115. Go style

Prefer:

- small cohesive packages;
- explicit structs;
- explicit errors;
- composition;
- `context.Context`;
- standard library where practical;
- straightforward concurrency;
- minimal reflection;
- minimal code generation.

Do not build an internal framework.

---

# 116. Context handling

All external operations should accept appropriate contexts.

Examples:

- Docker operations;
- DNS updates;
- TCP upstream dialing;
- HTTP gateway configuration;
- health checks;
- daemon requests.

Do not allow network operations to block indefinitely.

---

# 117. Timeouts

Define reasonable configurable defaults for:

```text
Docker API operations
Compose startup
TCP target dial
HTTP gateway update
health checks
daemon requests
```

Timeouts should produce meaningful diagnostics.

---

# 118. Graceful daemon shutdown

Handle:

```text
SIGTERM
SIGINT
```

Shutdown sequence:

1. reject new mutations;
2. cancel event watchers;
3. stop reconciliation loop;
4. close TCP listeners;
5. close control socket;
6. flush logs;
7. close state database.

Do not automatically stop Docker environments just because the Codock daemon exits.

---

# 119. Daemon restart

On startup:

```text
open database
↓
validate schema
↓
inspect Docker
↓
inspect managed infrastructure
↓
reconcile
↓
begin event watcher
↓
serve API
```

Daemon startup should repair recoverable state drift automatically.

---

# 120. State migrations

If using SQLite, embed migrations into the binary.

Requirements:

- ordered;
- versioned;
- tested;
- transactional where possible;
- safe across upgrades.

Do this from the first schema version.

---

# 121. Manifest migrations

Project manifest versions must be explicit.

Example:

```yaml
version: 1
```

Future incompatible versions should either:

- be migrated;
- or produce clear upgrade instructions.

Never reinterpret old manifests silently.

---

# 122. IDs

Use opaque internal identifiers.

Potential candidates:

```text
UUIDv7
ULID
```

Human-readable slugs must remain separate from internal IDs.

Choose through normal engineering judgment or ADR if needed.

---

# 123. Testing strategy

Testing is a first-class requirement.

Layers:

```text
unit
integration
end-to-end
platform
```

Do not rely exclusively on mocked Docker APIs.

Core networking behavior needs real integration tests.

---

# 124. Unit tests

Cover:

- slug generation;
- environment naming;
- hostname generation;
- manifest parsing;
- manifest validation;
- config precedence;
- endpoint allocation;
- desired state generation;
- reconciliation diff logic;
- error classification;
- command formatting;
- state-machine transitions.

---

# 125. Integration tests

Use real Docker where possible.

Create fixtures such as:

```text
test/fixtures/
  simple-http/
  postgres/
  redis/
  multi-project/
  multi-environment/
  conflicting-ports/
  explicit-container-name/
  shared-volume-name/
```

Do not mock away the behavior that Codock exists to manage.

---

# 126. Fundamental E2E scenario

Project A:

```text
frontend :3000
api      :8080
postgres :5432
redis    :6379
```

Project B:

```text
frontend :3000
api      :8080
postgres :5432
redis    :6379
```

Run both.

Validate:

```bash
curl https://project-a.dev.test
curl https://project-b.dev.test

curl https://api.project-a.dev.test
curl https://api.project-b.dev.test
```

Then:

```bash
psql -h db.project-a.dev.test -p 5432
psql -h db.project-b.dev.test -p 5432
```

And:

```bash
redis-cli -h redis.project-a.dev.test -p 6379
redis-cli -h redis.project-b.dev.test -p 6379
```

Every endpoint must resolve to the correct isolated project.

---

# 127. Database isolation test

Insert into project A:

```text
project=A
```

Insert into project B:

```text
project=B
```

Confirm each external hostname reaches the correct database.

Also confirm default Compose volumes are isolated.

---

# 128. Container recreation test

Test:

1. run environment;
2. record stable external endpoint;
3. recreate PostgreSQL container;
4. ensure Docker host port changes or may change;
5. wait for reconciliation;
6. reconnect using the same external Codock endpoint.

The external endpoint must remain unchanged.

---

# 129. Daemon crash test

Test:

1. run two environments;
2. kill Codock daemon;
3. verify containers remain running;
4. restart daemon;
5. verify state recovery;
6. verify TCP endpoints work again;
7. verify HTTP endpoints work again.

---

# 130. Worktree E2E test

Run:

```text
payments/main
payments/feature-auth
```

with identical Compose service ports.

Validate complete isolation.

---

# 131. Compose override test

Original Compose:

```yaml
services:
  db:
    ports:
      - "5432:5432"
```

Codock must run two copies of this project without source modification.

This test is mandatory.

---

# 132. Security test

Verify that a managed PostgreSQL endpoint is not reachable through the machine's normal LAN IP.

The intended path should only exist through loopback.

---

# 133. Platform tests

Run critical networking tests on:

```text
macOS Intel if available
macOS Apple Silicon
Linux amd64
Linux arm64 where practical
```

At minimum, macOS Apple Silicon and Linux amd64 should receive strong CI or release validation.

---

# 134. Performance expectations

Codock is a development tool, not a production service mesh.

Reasonable goals:

- nearly instant CLI startup;
- low idle daemon CPU usage;
- modest daemon memory usage;
- hundreds of local endpoints should be manageable;
- TCP proxy overhead should be insignificant for normal development workloads;
- reconciliation should be incremental.

Do not over-optimize before correctness.

---

# 135. Debugging commands

Provide or plan:

```bash
codock debug state
codock debug compose
codock debug dns
codock debug proxies
codock debug docker
codock debug gateway
```

Example:

```bash
codock debug state --json
```

Potential output:

```json
{
  "environment": {
    "project": "payments",
    "name": "main"
  },
  "endpoints": [
    {
      "name": "db",
      "hostname": "db.payments.dev.test",
      "ip": "127.80.1.10",
      "port": 5432,
      "target": "127.0.0.1:49173"
    }
  ]
}
```

Codock should be diagnosable without manually querying SQLite.

---

# 136. Compatibility with normal Docker tooling

Codock must not hide Docker from users.

These should continue to work:

```text
docker ps
docker inspect
docker logs
docker compose ...
```

Codock-managed containers must remain normal Docker containers.

---

# 137. Escape hatch

A project using Codock must remain a standard Docker Compose project.

Codock should not create an irreversible proprietary runtime dependency.

Developers should still be able to bypass Codock and run Compose directly if they choose.

---

# 138. Product philosophy

Codock must not become:

```text
another Docker Compose implementation
```

Codock should be:

```text
a developer-experience layer over Docker Compose
```

It should add:

- stable local naming;
- isolation;
- endpoint routing;
- orchestration conveniences;
- local certificates;
- diagnostics;
- recovery.

Compose remains responsible for defining services.

---

# 139. MVP non-goals

Do not implement initially:

- Kubernetes;
- Kubernetes manifests;
- production deployment;
- cloud deployment;
- Windows;
- Podman;
- UDP;
- GUI;
- remote development;
- public tunnels;
- multi-host networking;
- distributed service discovery;
- secrets management;
- full Kafka support;
- source-code rewriting;
- automatic `.env` mutation;
- IDE plugins;
- plugin marketplace;
- production-grade service mesh functionality.

---

# 140. Mandatory initial ADRs

Create:

```text
docs/adr/
```

Naming:

```text
0001-implementation-language.md
0002-cli-daemon-architecture.md
...
```

ADR template:

```markdown
# Title

## Status

Accepted

## Context

...

## Decision

...

## Consequences

### Positive

...

### Negative

...

## Alternatives Considered

...
```

---

# ADR-0001 — Implementation language

Expected decision:

```text
Go
```

Evaluate:

- Go;
- Rust;
- TypeScript;
- Python.

---

# ADR-0002 — CLI and daemon architecture

Expected direction:

```text
thin CLI
+
persistent per-user daemon
```

Explain why the daemon is useful for:

- long-lived TCP listeners;
- Docker event subscriptions;
- reconciliation;
- shared gateway state;
- endpoint allocation;
- DNS management.

---

# ADR-0003 — TCP endpoint addressing

Decision to evaluate and likely accept:

```text
one stable loopback IP per external TCP endpoint
```

rather than:

```text
one arbitrary public host port per service
```

Explain why DNS names alone cannot distinguish generic TCP connections reaching the same IP and port.

This is a foundational ADR.

---

# ADR-0004 — HTTP routing

Evaluate:

```text
Caddy
Traefik
nginx
custom Go reverse proxy
```

Expected direction:

```text
one global programmable HTTP/HTTPS reverse proxy
```

---

# ADR-0005 — Local domain

Expected decision:

```text
dev.test
```

Explain why Codock should not use `.local` as its default namespace.

---

# ADR-0006 — Persistent state

Evaluate:

```text
SQLite
bbolt
JSON
```

Expected choice:

```text
SQLite
```

---

# ADR-0007 — Compose mutation strategy

Expected decision:

```text
generated Compose overrides
```

Do not mutate source Compose files.

---

# ADR-0008 — MVP name resolution

Evaluate and likely choose:

```text
managed /etc/hosts section
```

for the first implementation.

Document future migration to a local DNS resolver.

---

# ADR-0009 — Local HTTPS

Expected direction:

```text
Codock-managed local certificate authority
```

Document trust, untrust, certificate issuance, and storage.

---

# ADR-0010 — Docker TCP exposure

Expected decision:

```text
Docker ephemeral loopback host binding
+
stable Codock loopback endpoint
```

---

# ADR-0011 — Environment identity

Define:

```text
project identity
environment identity
Compose project name
internal ID
```

and collision rules.

---

# ADR-0012 — Daemon protocol

Evaluate:

```text
HTTP over Unix socket
ConnectRPC
gRPC
```

---

# ADR-0013 — Reconciliation architecture

Document:

```text
desired state
actual state
diff
apply
```

and recovery expectations.

---

# ADR-0014 — Privileged operations

Define separation between:

```text
privileged setup
```

and:

```text
unprivileged daily operation
```

---

# ADR-0015 — HTTP gateway deployment model

Evaluate:

```text
Docker-hosted gateway
```

versus:

```text
native gateway process
```

Include macOS and Linux implications.

---

# ADR-0016 — Effective Compose parsing

Decide whether Codock should obtain canonical Compose state from:

```text
docker compose config
```

or from a Compose library.

Avoid implementing partial Compose semantics.

---

# 141. Required documentation

Create:

```text
README.md

docs/
  architecture.md
  concepts.md
  networking.md
  configuration.md
  security.md
  troubleshooting.md
  development.md
  testing.md
  open-questions.md
  adr/
```

---

# 142. `architecture.md`

Include:

- system context;
- components;
- control plane;
- data plane;
- sequence diagrams;
- reconciliation;
- resource ownership;
- daemon lifecycle.

Use Mermaid diagrams.

Example:

```mermaid
flowchart LR
    CLI["Codock CLI"] --> Daemon["Codock Daemon"]
    Daemon --> Docker["Docker Runtime"]
    Daemon --> Resolver["Local Resolver"]
    Daemon --> TCP["TCP Proxy Manager"]
    Daemon --> HTTP["HTTP Gateway"]
    Daemon --> State["State Store"]
```

---

# 143. `concepts.md`

Clearly define:

- project;
- environment;
- service;
- endpoint;
- internal endpoint;
- external endpoint;
- desired state;
- actual state;
- reconciliation;
- managed resource.

---

# 144. `networking.md`

Document in detail:

- Compose network isolation;
- host loopback semantics;
- HTTP hostname routing;
- TCP limitations;
- loopback IP strategy;
- Docker ephemeral ports;
- DNS/name resolution;
- local HTTPS;
- macOS versus Linux;
- network security model.

---

# 145. `security.md`

Create an initial threat model.

Assets:

- host;
- Docker daemon;
- project data;
- databases;
- Codock state DB;
- daemon socket;
- local CA;
- generated Compose configuration.

Threats:

- accidental LAN exposure;
- malicious project manifest;
- shell injection;
- Docker socket privilege escalation;
- symlink attacks;
- unsafe file replacement;
- configuration poisoning;
- insecure CA key permissions;
- deletion of non-Codock Docker resources.

Mitigations must be documented.

---

# 146. `open-questions.md`

Track unresolved decisions rather than allowing them to disappear into code.

Initial questions:

1. Should Caddy run in Docker or natively?
2. Should the MVP already use a DNS server instead of `/etc/hosts`?
3. Which exact `127/8` range should Codock reserve?
4. Should IP allocation be sequential, deterministic, or hybrid?
5. How should Codock bind HTTP 80/443 across supported platforms?
6. HTTP-over-Unix-socket, ConnectRPC, or gRPC?
7. SQLite or bbolt?
8. How much endpoint inference should `codock init` perform?
9. How should Compose profiles be exposed?
10. What limitations exist under rootless Docker?
11. How should Linux CA trust be handled across distributions?
12. How should environment names be inferred from Git?
13. How should duplicate project slugs be handled?
14. How should multiple Docker contexts be represented?
15. What is the minimum supported Docker Compose version?

Resolve only those required to unblock the current milestone.

---

# 147. Build tooling

Provide a simple development interface.

Example:

```text
Makefile
```

Commands:

```bash
make build
make test
make lint
make integration
make e2e
```

Do not create an elaborate internal build platform.

---

# 148. Go quality tooling

Use appropriate tools such as:

```text
gofmt
go vet
staticcheck
golangci-lint
```

Avoid adding dependencies for trivial functionality already covered well by the standard library.

---

# 149. Versioning

Use semantic versioning.

Pre-1.0:

```text
0.x.y
```

`codock version` should display:

```text
Codock version
Git commit
build date
Go version
OS
architecture
```

---

# 150. CI

Configure GitHub Actions.

Initial jobs:

```text
lint
unit-test
build-linux
build-macos
integration-test
```

Add platform-specific E2E jobs as infrastructure permits.

---

# 151. Releases

Prepare for a release pipeline such as GoReleaser.

Target binaries:

```text
darwin/amd64
darwin/arm64
linux/amd64
linux/arm64
```

Do not build a complicated packaging ecosystem before the core architecture is validated.

---

# 152. Future installation

Desired macOS experience:

```bash
brew install codock
```

Linux should eventually support a similarly straightforward package or release-binary installation.

Avoid insecure installation practices.

---

# 153. Product requirements — P0

These are required for Codock's first meaningful version.

## P0.1

Run multiple Docker Compose projects with identical internal service ports.

## P0.2

Stable local HTTP names.

## P0.3

Multiple PostgreSQL instances exposed simultaneously on canonical port `5432`.

## P0.4

Multiple Redis instances exposed simultaneously on canonical port `6379`.

## P0.5

macOS support.

## P0.6

Linux support.

## P0.7

Do not modify source Compose files.

## P0.8

Do not expose managed services to LAN by default.

## P0.9

Support:

```text
codock up
codock down
codock ps
codock endpoint
codock doctor
```

## P0.10

Recover after daemon restart.

## P0.11

Support multiple environments of the same project.

---

# 154. Product requirements — P1

After the core:

- trusted local HTTPS;
- Git branch environment inference;
- worktree improvements;
- `codock logs`;
- `codock exec`;
- `codock open`;
- `codock gc`;
- shell completion;
- richer diagnostics;
- schema tooling;
- PostgreSQL adapter;
- Redis adapter;
- automatic daemon startup.

---

# 155. Product requirements — P2

Potential later features:

- real local DNS server;
- wildcard DNS;
- local dashboard;
- tray application;
- Podman;
- UDP;
- richer service adapters;
- plugin architecture;
- IDE integrations;
- environment templates;
- sharable team configuration.

---

# 156. Success criteria

The primary success criterion:

> A developer can run a reasonable number of local projects simultaneously without thinking about host ports.

Supporting indicators:

- zero manual port reassignment;
- predictable endpoints;
- minimal onboarding;
- clear diagnostics;
- no normal cross-project collisions;
- stable endpoints after container recreation;
- switching projects means changing names, not remembering numbers.

---

# 157. Target developer journey

Installation:

```bash
install codock
codock setup
```

Inside a project:

```bash
cd ~/code/payments
codock init
codock up
```

Output:

```text
Environment payments/main is ready

Web:
  https://payments.dev.test

API:
  https://api.payments.dev.test

PostgreSQL:
  db.payments.dev.test:5432
```

Second project:

```bash
cd ~/code/catalog
codock init
codock up
```

No port conflict.

No manual networking changes.

---

# 158. Uninstallability

Codock must be reversible.

Plan for:

```bash
codock uninstall
```

It should be capable of removing, as appropriate:

- daemon registration;
- resolver integration;
- managed `/etc/hosts` section;
- local CA;
- HTTP gateway;
- Codock Docker network;
- runtime files;
- optional state.

Do not leave unexplained system modifications behind.

---

# 159. VPN compatibility

VPN software may modify:

- DNS configuration;
- route tables;
- local networking.

`codock doctor` should identify obvious conflicts when possible.

Use loopback addressing specifically to minimize interaction with external routes.

---

# 160. User-facing progress output

Interactive `codock up` may show:

```text
✓ Validated configuration
✓ Started Docker services
✓ Registered HTTP routes
✓ Registered TCP endpoints
✓ Updated local resolution
✓ Environment is ready
```

Respect:

```text
NO_COLOR
```

Do not rely on color alone.

For non-TTY output, use plain line-oriented output.

---

# 161. Operation IDs

Longer daemon mutations may use:

```text
operation_id
```

for log correlation.

Useful for:

```text
up
down
reconcile
repair
gc
```

---

# 162. Atomicity

Where possible, mutations should be transactional at the Codock state level.

For operations spanning external systems, document compensating actions.

Example:

```text
Allocate endpoint
Generate override
Run Compose
Discover host binding
Configure TCP proxy
Configure DNS
Mark active
```

If step 4 fails, Codock must know what has already been applied.

---

# 163. Resource cleanup safety

Before deleting:

```text
container
network
generated config
route
listener
DNS entry
```

verify that the resource is Codock-owned.

Names alone are insufficient proof.

---

# 164. Thread safety

Long-lived daemon managers must safely support concurrent requests.

Avoid global mutable state without synchronization.

Prefer explicit ownership and synchronization boundaries.

---

# 165. Compose profiles

Do not block future support.

Potential syntax:

```bash
codock up --profile observability
```

But do not make full Compose flag passthrough a requirement for the initial vertical slice.

---

# 166. Compose argument passthrough

Avoid indiscriminately forwarding arbitrary arguments to Docker Compose.

Codock must own enough semantics to guarantee isolation.

Add explicit support for important options as needed.

---

# 167. Definition of Done — feature

A feature is not complete until applicable pieces include:

- implementation;
- unit tests;
- integration tests;
- error handling;
- useful logs;
- documentation;
- cleanup behavior;
- cross-platform review;
- ADR if architecture changes.

---

# 168. Definition of Done — MVP

The MVP is complete when the following can be demonstrated automatically.

Project A:

```text
frontend :3000
api      :8080
postgres :5432
redis    :6379
```

Project B:

```text
frontend :3000
api      :8080
postgres :5432
redis    :6379
```

Both run simultaneously.

Host access:

```text
https://project-a.dev.test
https://api.project-a.dev.test
db.project-a.dev.test:5432
redis.project-a.dev.test:6379
```

and:

```text
https://project-b.dev.test
https://api.project-b.dev.test
db.project-b.dev.test:5432
redis.project-b.dev.test:6379
```

All endpoints must work.

No manual port changes.

No permanent source Compose modifications.

No accidental LAN exposure.

---

# 169. Phase 0 — Technical validation

Before building the complete product, validate the key assumptions with focused spikes.

Do not build a large architecture on top of unverified host-networking assumptions.

---

# 170. Spike A — Multiple loopback IPs

Validate on:

```text
macOS + Docker Desktop
Linux + Docker Engine
```

that native processes can simultaneously bind:

```text
127.80.1.10:5432
127.80.1.11:5432
```

Document exact behavior.

---

# 171. Spike B — Docker ephemeral loopback publication

Run PostgreSQL with the container port:

```text
5432
```

published to an automatically selected host port bound to loopback.

Discover the resulting host port reliably.

---

# 172. Spike C — PostgreSQL TCP forwarding

Create:

```text
127.80.1.10:5432
 ->
127.0.0.1:<ephemeral-port>
```

Verify using real:

```bash
psql
```

Do not consider a raw TCP echo server sufficient validation.

---

# 173. Spike D — Two PostgreSQL instances

Run:

```text
postgres A :5432
postgres B :5432
```

through:

```text
127.80.1.10:5432
127.80.1.11:5432
```

Verify distinct data.

This is one of the most important early technical proofs.

---

# 174. Spike E — HTTP hostname routing

Run:

```text
frontend-a:3000
frontend-b:3000
```

Expose them through:

```text
a.dev.test
b.dev.test
```

through one gateway.

Validate WebSockets if easy.

---

# 175. Spike F — Compose override

Starting Compose:

```yaml
services:
  postgres:
    image: postgres
    ports:
      - "5432:5432"
```

Generate an override that allows two project environments to run simultaneously without modifying the source file.

This is mandatory before proceeding deeply into orchestration.

---

# 176. Spike G — macOS Docker Desktop

Explicitly validate assumptions around:

- ephemeral port binding;
- host loopback;
- Docker Desktop VM networking;
- shared HTTP network;
- container reachability;
- gateway deployment.

Do not assume Linux results automatically apply to macOS.

Document differences.

---

# 177. Phase 1 — First vertical slice

Build only enough to achieve the central product hypothesis.

Include:

```text
CLI
daemon
state persistence
Docker Compose execution
generated override
hosts resolver
TCP proxy
HTTP routing
PostgreSQL
```

Commands:

```text
codock up
codock down
codock ps
codock endpoint
codock doctor
```

Avoid expanding scope prematurely.

---

# 178. Phase 2 — Robustness

Add:

- Docker events;
- reconciliation;
- daemon crash recovery;
- Redis;
- trusted HTTPS;
- garbage collection;
- stronger errors;
- stronger macOS/Linux test coverage.

---

# 179. Phase 3 — Developer experience

Add:

- `codock init`;
- Git environment detection;
- worktree UX;
- `codock logs`;
- `codock exec`;
- `codock open`;
- shell completions;
- richer diagnostics;
- configuration tooling.

---

# 180. Phase 4 — Extensibility

Then consider:

- local DNS server;
- service adapters;
- additional protocols;
- plugin architecture;
- dashboard;
- IDE integration.

Do not implement a plugin architecture unless real extension requirements justify it.

---

# 181. Recommended implementation order

Use approximately this sequence:

```text
1. Repository skeleton
2. CI
3. Core domain model
4. Initial ADRs
5. Loopback networking spike
6. Docker ephemeral-port spike
7. PostgreSQL TCP proxy spike
8. Multi-PostgreSQL spike
9. HTTP gateway spike
10. Compose override spike
11. macOS networking validation
12. Configuration model
13. SQLite state store
14. Daemon protocol
15. CLI ↔ daemon communication
16. Endpoint allocator
17. Resolver abstraction
18. Docker runtime adapter
19. Compose orchestration
20. TCP proxy manager
21. HTTP route manager
22. Desired-state model
23. Reconciler
24. codock up
25. codock down
26. codock endpoint
27. codock ps
28. codock doctor
29. Multi-project E2E
30. Docker event recovery
31. Redis
32. HTTPS
33. Platform hardening
```

---

# 182. Development method

For each major technical hypothesis:

```text
hypothesis
↓
small spike
↓
real integration test
↓
validate
↓
document
↓
productionize
```

Especially apply this to:

- loopback networking;
- Docker Desktop;
- Compose overrides;
- DNS;
- HTTPS;
- privileged operations.

Do not spend weeks building abstractions around unvalidated networking behavior.

---

# 183. Anti-patterns

Do not solve Codock like this:

```text
project A database = localhost:5432
project B database = localhost:5433
project C database = localhost:5434
```

That preserves the original problem.

Do not assume:

```text
everything can be routed through an HTTP reverse proxy
```

PostgreSQL is not HTTP.

Do not:

```text
rewrite compose.yaml silently
```

Do not:

```text
mount the Docker socket into every infrastructure container
```

Do not:

```text
run the full Codock daemon as root
```

Do not:

```text
implement Docker Compose internally
```

Do not:

```text
build Kubernetes-lite
```

Do not introduce numerous internal microservices for a local daemon.

---

# 184. Decision principles

When several implementations are valid, prefer in this order:

```text
Names over ports.
Convention over configuration.
Stable interfaces over internal implementation details.
Isolation over shared mutable global state.
Local-only exposure over convenience.
Reconciliation over manual repair.
Generated overlays over source mutation.
Explicit behavior over surprising magic.
Simple core over premature extensibility.
Cross-platform correctness over platform-specific shortcuts.
```

---

# 185. Critical product invariant

Do not sacrifice the central product property merely because a simpler implementation exists.

The following must remain true:

> Two independent instances of the same type of service must be able to use the same canonical port from the developer's point of view.

For example:

```text
db.project-a.dev.test:5432
db.project-b.dev.test:5432
db.project-c.dev.test:5432
```

must all be possible simultaneously.

If an implementation ultimately requires:

```text
project-a -> 5432
project-b -> 5433
project-c -> 5434
```

it has failed the primary Codock product requirement.

---

# 186. First real milestone

The first meaningful Codock milestone is not a polished CLI.

It is this.

Terminal A:

```bash
cd fixture-a
codock up
```

Terminal B:

```bash
cd fixture-b
codock up
```

Then:

```bash
psql -h db.fixture-a.dev.test -p 5432
psql -h db.fixture-b.dev.test -p 5432
```

Both connections work simultaneously.

And:

```bash
curl https://api.fixture-a.dev.test
curl https://api.fixture-b.dev.test
```

Both return responses from the correct project.

If that behavior works reliably on both macOS and Linux, Codock's central technical hypothesis has been validated.

---

# 187. First deliverables expected from the implementation agent

Do **not** immediately generate hundreds of production files.

Start by producing:

1. architecture analysis;
2. explicit assumptions;
3. technical risk register;
4. initial ADR set;
5. proposed domain model;
6. daemon architecture;
7. CLI architecture;
8. networking architecture;
9. macOS/Linux compatibility analysis;
10. state model;
11. security model;
12. test strategy;
13. implementation roadmap;
14. initial repository layout;
15. list of technical spikes.

Then implement and execute the critical technical spikes.

Only after those spikes validate the architecture should the main vertical slice be built.

---

# 188. Technical risk register

The implementation should explicitly track at least these risks.

## Risk 1 — macOS loopback behavior

The assumptions around multiple `127.x.x.x` listeners must be verified on macOS.

## Risk 2 — Docker Desktop forwarding

Docker Desktop introduces a VM boundary and may behave differently from native Linux Docker Engine.

## Risk 3 — Compose override semantics

Removing/replacing existing `ports` definitions must be verified across the supported Compose versions.

## Risk 4 — Ports 80/443

Binding standard HTTP ports may have privilege or conflict implications.

## Risk 5 — Local CA trust

macOS and Linux distributions expose different trust-store mechanics.

## Risk 6 — Rootless Docker

Networking restrictions may affect the chosen architecture.

## Risk 7 — VPN interference

VPNs can alter local DNS and routing behavior.

## Risk 8 — User-defined global names

Explicit `container_name`, networks, and volumes may break isolation.

## Risk 9 — Protocol-specific routing

Some services such as Kafka cannot be fully abstracted through generic TCP forwarding.

## Risk 10 — State drift

Users can manipulate Docker resources outside Codock.

The reconciler must tolerate this.

---

# 189. Product boundaries

Codock should own:

```text
local developer addressing
local endpoint stability
Compose environment isolation
local service exposure
local routing
local name resolution
local HTTPS
environment lifecycle convenience
diagnostics
reconciliation
```

Codock should not own:

```text
application source
database schemas
production deployments
cloud resources
application secrets
business logic
Docker image contents
```

---

# 190. Final product intent

Codock should make the developer stop asking:

```text
Which port was the database for this repository using?
```

and instead naturally use:

```text
db.<project>.dev.test
```

A developer should be able to run:

```text
one project
five projects
two worktrees
three feature branches
```

without manually constructing a port allocation scheme.

The complexity of:

- Docker networking;
- ephemeral ports;
- TCP forwarding;
- HTTP routing;
- DNS;
- local TLS;
- lifecycle management;
- reconciliation;
- collision avoidance;

belongs inside Codock.

It should not leak into day-to-day development.

Build Codock around that invariant.
