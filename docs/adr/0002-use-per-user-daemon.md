# Use a Per-User Daemon

## Status

Proposed

## Context

Codock must retain TCP listeners, manage an HTTP gateway, observe Docker events, serialize environment mutations, and reconcile after the initiating CLI process exits.
Daily operation must remain unprivileged and private to one local user.

## Decision

Use a thin `codock` CLI and a persistent per-user daemon mode in the same binary.
Run it through a LaunchAgent on macOS or a systemd user service on Linux, with a foreground fallback.
Use a lifetime process lock and private Unix socket.

## Consequences

The daemon can own long-lived state without a system-wide root process.
Operations survive CLI disconnection because their desired state and progress are durable.
Install and upgrade logic must manage user-service registration and protocol negotiation.

## Alternatives Considered

A CLI-only process cannot retain or reconcile the data plane.
A system-wide daemon expands multi-user authorization and privilege scope.
Silent unsupervised autospawn creates process and ownership races.
