# Use One Loopback IP per TCP Endpoint

## Status

Proposed

## Context

Generic TCP servers do not receive the DNS name a client originally resolved.
Two PostgreSQL endpoints on one IP and port therefore cannot be routed by hostname alone.
Codock must let independent projects use port 5432 at the same time.

## Decision

Allocate one persistent address from a configurable `127.80.0.0/16` pool to every TCP endpoint.
Bind the endpoint's canonical public port on that address and proxy to Docker's loopback-only ephemeral host binding.
Use a flat persisted allocator with deterministic first-candidate selection and collision probing only on first allocation.

## Consequences

TCP endpoints preserve canonical ports and stable names.
macOS requires privileged `/32` loopback-alias reconciliation; Linux behavior requires release-host validation.
A conflict with an existing allocation degrades the endpoint instead of changing its address silently.

## Alternatives Considered

Arbitrary public ports violate Codock's core invariant.
One address per environment wastes more address space.
Protocol inspection is not generic and still cannot recover a DNS name for PostgreSQL or Redis.
