# Use Loopback-Only Ephemeral Docker Publications

## Status

Proposed

## Context

Native HTTP and TCP proxies need a portable route to project containers on Docker Desktop and Linux.
Fixed host ports conflict and direct container-IP routing is not portable.

## Decision

Publish each managed target to an automatically assigned host port on `127.0.0.1`.
Discover the resulting binding through the Engine API and refresh it after Docker events and reconciliation.
Require Docker Engine 28 or newer and reject remote Docker contexts.

## Consequences

The native data plane uses one cross-platform upstream model and project containers do not join a global gateway network.
Temporary ports remain implementation details.
Rootless Docker and every supported Docker Desktop/Engine combination require capability tests.

## Alternatives Considered

Direct container addresses fail across Docker Desktop's VM boundary.
A gateway network expands cross-project connectivity.
Older Engines need separate mitigation for documented localhost publication exposure.
