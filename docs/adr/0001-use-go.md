# Use Go for Codock

## Status

Proposed

## Context

Codock needs standalone macOS and Linux binaries, concurrent network services, Unix sockets, process management, Docker integration, and cross-compilation.
The primary binary should not require a separate language runtime.

## Decision

Use Go 1.26 for the CLI, daemon, embedded gateway integration, and privileged host helper.
Build release artifacts for macOS and Linux on amd64 and arm64.

## Consequences

Go's networking and process APIs fit the daemon and proxy workloads, and one codebase covers all runtime components.
Release tests must still run natively because cross-compilation does not prove host-network behavior.

## Alternatives Considered

Rust offers stronger compile-time memory guarantees but raises delivery cost for the initial team.
TypeScript and Python need a runtime or a more complex standalone packaging toolchain.
