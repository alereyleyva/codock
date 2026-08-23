# Install Codock

Codock does not yet have a published end-user package.
Package candidates exist, but the production signing and host matrix are still open.
The [release matrix](release-support.md) lists every open package and host gate.

Do not install only the two raw binaries and expect `codock setup` to work.
Setup verifies a package-owned privileged host helper at a fixed path, and that trust path is part of the release boundary.

## Prerequisites

Before installing a release package:

1. Confirm that the exact OS, architecture, Docker, Compose, and package row is marked `Supported` in the [release matrix](release-support.md).
2. Start Docker and select a local context.
3. Check the required versions.

```bash
docker version
docker compose version
docker context show
```

Docker Engine must be 28.0.0 or newer.
Docker Compose must be 2.24.4 or newer.
Codock rejects remote contexts because it cannot enforce local-only host listeners through them.

## Package installation

No download URL is published yet.
Do not install artifacts copied from CI or an unsigned local build.

The macOS release is an architecture-specific `.pkg` signed with Developer ID Installer, notarized by Apple, and stapled.
Check its SHA-256 file and run these checks before installation:

```bash
shasum -a 256 -c codock-<version>-darwin-<arch>.pkg.sha256
pkgutil --check-signature codock-<version>-darwin-<arch>.pkg
spctl --assess --type install --verbose=2 codock-<version>-darwin-<arch>.pkg
```

Linux releases come from a signed APT repository.
The repository setup command and signing-key fingerprint will be published with the first supported release.
Do not install a standalone `.deb` from an untrusted source.

Each package installs both `codock` and its host helper.
The helper path is `/Library/PrivilegedHelperTools/com.codock.host-helper` on macOS and `/usr/libexec/codock-host-helper` on Linux.
Do not copy, replace, re-sign, or run the helper by hand.

## Configure the host

After package installation, run setup as your normal user:

```bash
codock setup
codock doctor
```

Do not use `sudo codock setup`.
Codock shows proposed changes first and uses `sudo` only for the fixed helper enrollment command.
Daily `up`, `down`, `ps`, `endpoint`, and `doctor` commands run without elevation.

Setup creates private per-user state, registers the per-user daemon, verifies Docker, enrolls the package-owned helper, and reconciles the local resolver and listeners.
Repeating setup is safe after an interruption.

## Build the repository

Go 1.26 is required for a development build.

```bash
make build
make test
```

The binaries are written to `bin/`.
This is useful for development and tests, but it is not a supported installation and does not create a trusted helper package.

Release maintainers can build package candidates with an explicit version and architecture:

```bash
make package-debian VERSION=0.1.0 ARCH=amd64
make package-debian VERSION=0.1.0 ARCH=arm64
make package-apt VERSION=0.1.0
make package-macos VERSION=0.1.0 ARCH=arm64 PACKAGE_FLAGS=--unsigned
```

The Debian and APT targets must run on Linux.
APT generation requires both Debian architectures in `dist/`, an imported signing key, and `CODOCK_APT_SIGNING_KEY_FINGERPRINT`.
The macOS target requires macOS package tools and signs and notarizes by default.
`--unsigned` is only for local package inspection and does not produce a release artifact.

Do not invent a privileged source-install procedure.
The package trust, ownership receipt, service registration, and uninstall path must be validated together.

Continue with [getting started](getting-started.md).
For removal and data retention, read [uninstall](troubleshooting.md#uninstall-codock).
