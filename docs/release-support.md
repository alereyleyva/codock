# Release support

This page records release eligibility and completed validation as of 2026-08-21.
Eligibility comes from the [release contract](../specs/001-codock-local-orchestration/spec.md#release-contract).
An eligible target is not supported until its package and full host path pass release validation.

## Requirements

Every target requires:

- a local Docker context;
- an upstream-supported Docker Engine version 28.0.0 or newer;
- Docker Compose 2.24.4 or newer through `docker compose`;
- `amd64` or `arm64` hardware;
- enough authority to run the narrow changes shown by `codock setup`.

Remote Docker contexts and alternative container runtimes are not supported.
Windows is outside this release.

## Validation status

`Supported` means the package, setup, runtime, security, recovery, data-safety, and uninstall suites passed on that exact row.
`Partial` means useful evidence exists but at least one release gate remains.
`Pending` means the row has no release-host evidence.

No row is fully supported yet.
Do not treat the cross-compiled binaries as validated packages.

| OS | Architecture | Docker distribution | Engine | Compose | Package | Status |
|---|---|---|---:|---:|---|---|
| macOS 26.5.2 | arm64 | OrbStack | 29.4.0 | 5.1.2 | macOS `.pkg`: assembly, signing, notarization, install, and removal pending | Partial |
| macOS 26 | arm64 | Docker Desktop | Pending | Pending | macOS `.pkg`: pending | Pending |
| macOS 26 | amd64 | Docker Desktop | Pending | Pending | macOS `.pkg`: pending | Pending |
| macOS 15 | arm64 | Docker Desktop | Pending | Pending | macOS `.pkg`: pending | Pending |
| macOS 15 | amd64 | Docker Desktop | Pending | Pending | macOS `.pkg`: pending | Pending |
| Ubuntu 26.04 LTS | amd64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Ubuntu 26.04 LTS | arm64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Ubuntu 24.04 LTS | amd64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Ubuntu 24.04 LTS | arm64 | Docker Engine | 29.1.3 | 2.40.3 | Source-development install passed; Debian package assembly and validation pending | Partial |
| Ubuntu 22.04 LTS | amd64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Ubuntu 22.04 LTS | arm64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Debian 13 | amd64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Debian 13 | arm64 | Docker Engine | Pending | Pending | Debian package: recipe and validation pending | Pending |
| Fedora 44 | amd64 | Docker Engine | Pending | Pending | RPM package: recipe and validation pending | Pending |
| Fedora 44 | arm64 | Docker Engine | Pending | Pending | RPM package: recipe and validation pending | Pending |
| Fedora 43 | amd64 | Docker Engine | Pending | Pending | RPM package: recipe and validation pending | Pending |
| Fedora 43 | arm64 | Docker Engine | Pending | Pending | RPM package: recipe and validation pending | Pending |
| Arch Linux rolling | amd64 | Docker Engine | Pending | Pending | Arch package and validation snapshot: pending | Pending |
| Arch Linux rolling | arm64 | Docker Engine | Pending | Pending | Arch package and validation snapshot: pending | Pending |

The macOS OrbStack row passed the real source-development helper, `/32` aliases, port 80 transfer, HTTP and TCP routing, LaunchAgent recovery, and uninstall path.
It did not use the signed and notarized release package.
The Ubuntu 24.04 arm64 row used the real source-development helper, port 80 listener, loopback addresses, systemd services, restart recovery, and uninstall path.
The installed path recovered HTTP, PostgreSQL, and Redis after 20 real Docker daemon restarts.
It did not use a release package or rootless Docker.
Physical-LAN isolation, installed-path Docker restart on the other matrix rows, signed macOS helper operation, and package lifecycle remain unvalidated.
See the [runtime evidence](../specs/001-codock-local-orchestration/runtime-validation.md) for test scope and failures.

## Build artifacts

The release workflow cross-builds raw `codock` and `codock-host-helper` binaries for `darwin/amd64`, `darwin/arm64`, `linux/amd64`, and `linux/arm64`.
Cross-building proves compilation only.

The repository contains macOS installer metadata and Linux systemd service metadata.
It does not yet assemble a signed and notarized macOS installer or native Linux packages.
The current source dependency graph passed `govulncheck` with no reachable vulnerabilities on 2026-08-21.
Package download instructions will be added only after those artifacts pass the matrix above.

Next: [install Codock](install.md) or read the [security model](security.md).
