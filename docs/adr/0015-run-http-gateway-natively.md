# Run the HTTP Gateway Natively

## Status

Proposed

## Context

The gateway must reach Docker-published upstreams consistently on macOS Docker Desktop and Linux while preserving project network isolation.

## Decision

Run the embedded Caddy gateway as an unprivileged native process.
Connect only to loopback host publications and control routes through a private Unix socket.
Do not attach the gateway to project Docker networks or give it Docker socket access.

## Consequences

One host-to-upstream model works across Docker Desktop's VM boundary and native Engine.
The gateway lifecycle is part of the per-user Codock service.
Port 80 requires a descriptor from the host helper.

## Alternatives Considered

A Docker-hosted gateway cannot use the host's `127.0.0.1` directly and would need platform-specific host routing or access to each project network.
Direct container-IP routing is not portable.
