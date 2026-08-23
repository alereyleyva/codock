# Limit the First Release Platform Matrix

## Status

Proposed

## Context

The original contract included every supported Ubuntu LTS, Debian stable, Fedora current and previous, and Arch Linux.
Each OS and architecture needs package, setup, runtime, recovery, network isolation, data safety, upgrade, and uninstall evidence.
Shipping that matrix at once would delay useful releases and spread validation too thin.

## Decision

Limit the first release to macOS 15 and 26, Ubuntu 24.04 LTS, and Debian 13 on `amd64` and `arm64`.
Use signed and notarized `.pkg` installers on macOS and a signed APT repository on Linux.
Defer Fedora, Arch Linux, RPM, and Homebrew.
Do not mark a row supported until the exact host and package path pass the release contract.

## Consequences

The first release has eight OS and architecture rows instead of an open-ended distribution matrix.
Package engineering can focus on Installer and APT trust, lifecycle, and rollback.
Adding a distribution or channel requires package tooling and complete host evidence; a cross-compiled binary is not enough.

## Alternatives Considered

Supporting every originally eligible distribution would create more untested combinations than the release process can currently sustain.
Publishing raw binaries would bypass the privileged helper trust model.
