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
- Add the Codock TCP proxy and validate stable `127.80.x.y:5432` endpoints, half-close behavior, and target updates after recreation.
- Add Redis and repeat the same-port isolation test on 6379.
- Add Caddy and validate hostname routing, streaming, WebSockets, SSE, uploads, and live route replacement.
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
