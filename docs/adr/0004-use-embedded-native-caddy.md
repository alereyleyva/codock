# Use an Embedded Native Caddy Gateway

## Status

Proposed

## Context

HTTP endpoints need exact-host routing, streaming, WebSockets, server-sent events, large request support, and dynamic route reconciliation.
The gateway must work through Docker Desktop's VM boundary and native Linux without receiving Docker socket access.

## Decision

Embed Caddy modules in Codock and run one unprivileged native gateway process.
Bind `127.0.0.1:80` through a helper-acquired descriptor, disable automatic HTTPS for this release, and route to Docker ports published on `127.0.0.1`.
Control the gateway through a private Unix socket from reconciled desired state.

## Consequences

Codock packages one tested HTTP implementation and avoids a separately installed gateway.
The gateway has no Docker access and does not join project networks.
Caddy increases binary size and dependency-review scope.

## Alternatives Considered

A custom Go reverse proxy reduces dependencies but makes Codock responsible for more HTTP edge behavior.
A container gateway cannot directly use host loopback upstreams and would need broad network access.
Traefik and nginx do not improve the first-release boundary.
