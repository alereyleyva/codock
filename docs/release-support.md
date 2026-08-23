# Release support

This page records release eligibility and completed validation as of 2026-08-23.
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
| macOS 26.5.2 | arm64 | OrbStack | 29.4.0 | 5.1.2 | Unsigned `.pkg` assembly and payload inspection passed; signing, notarization, installed upgrade, and removal pending | Partial |
| macOS 26 | arm64 | Docker Desktop | Pending | Pending | Signed `.pkg` host validation pending | Pending |
| macOS 26 | amd64 | Docker Desktop | Pending | Pending | Signed `.pkg` host validation pending | Pending |
| macOS 15 | arm64 | Docker Desktop | Pending | Pending | Signed `.pkg` host validation pending | Pending |
| macOS 15 | amd64 | Docker Desktop | Pending | Pending | Signed `.pkg` host validation pending | Pending |
| Ubuntu 24.04 LTS | amd64 | Docker Engine | Pending | Pending | `.deb` host validation pending | Pending |
| Ubuntu 24.04 LTS | arm64 | Docker Engine | 29.1.3 | 2.40.3 | `.deb` install, setup, HTTP/TCP runtime, Codock uninstall, package removal, and purge passed | Partial |
| Debian 13 | amd64 | Docker Engine | Pending | Pending | `.deb` host validation pending | Pending |
| Debian 13 | arm64 | Docker Engine | Pending | Pending | `.deb` host validation pending | Pending |

The macOS OrbStack row passed the real source-development helper, `/32` aliases, port 80 transfer, HTTP and TCP routing, LaunchAgent recovery, and uninstall path.
It did not use the signed and notarized release package.
The Ubuntu 24.04 arm64 row first used the source-development helper for the 20 real Docker daemon restart trials.
It then passed a separate release `.deb` lifecycle with package-owned paths, first-run daemon registration, helper enrollment, all 17 diagnostics, HTTP, PostgreSQL, Redis, Codock uninstall, package removal, and purge.
The package run did not repeat the 20 Docker restart trials and did not use rootless Docker.
Physical-LAN isolation, package-installed recovery on every matrix row, signed macOS helper operation, and the remaining package lifecycles are unvalidated.
Fedora, Arch Linux, RPM, and Homebrew are outside the first release.
See the [runtime evidence](../specs/001-codock-local-orchestration/runtime-validation.md) for test scope and failures.

## Build artifacts

The release workflow builds Debian `.deb` packages for `amd64` and `arm64`, signs a `stable/main` APT repository, builds macOS `.pkg` installers for both architectures, and stages the verified macOS installers and APT repository as a draft GitHub release from the matching tag.
It does not publish the draft; the remaining host gates and repository hosting must pass first.
The macOS job requires Developer ID certificates and App Store Connect credentials, then signs, notarizes, staples, and verifies each installer before upload.
Those credentialed steps have not run in this validation environment.

Local unsigned macOS package builds passed payload, architecture, ownership, removal-command, license, and checksum inspection for both architectures.
They are not publishable artifacts.
Debian package builds passed metadata and payload inspection for both architectures; two arm64 builds were byte-identical.
An ephemeral-key APT repository passed signature verification and package install/remove in Ubuntu 24.04 and Debian 13 arm64 containers on 2026-08-23.
That container run did not exercise systemd, helper enrollment, Docker routing, upgrade recovery, production-key trust, or physical-host isolation.
The installed arm64 package also passed helper enrollment, atomic hosts reconciliation, loopback-route validation, Codock uninstall, package removal, and purge under its hardened systemd unit in an Ubuntu 24.04 container.
That test replaced Docker's bind-mounted hosts file with a regular container file, so physical-host validation remains open.
The release workflow repeats package lifecycle checks on hosted `amd64` and `arm64` runners and requires a `release-signing` environment from an exact `v<version>` tag.
Repository administrators must configure required reviewers and tag-only deployment rules on that environment before adding signing secrets.
Publishing must retain the previous signed repository snapshot and package version until upgrade and downgrade recovery pass; repository hosting is not configured yet.
Once hosted, its signed metadata must be refreshed at least weekly so the 14-day `Valid-Until` window does not expire.
The current source dependency graph passed `govulncheck` with no reachable vulnerabilities on 2026-08-22.
Package download instructions will be added only after those artifacts pass the matrix above.

Next: [install Codock](install.md) or read the [security model](security.md).
