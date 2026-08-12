# Use Desired-State Reconciliation

## Status

Proposed

## Context

Docker resources, published ports, listeners, routes, resolver records, and processes can change outside Codock or during a crash.
Accepted mutations for one environment must run in request order, while unrelated environments must proceed concurrently.

## Decision

Persist accepted mutations in a FIFO queue per environment.
When an operation starts, persist its requested desired state and generation, observe actual state, and apply the difference through idempotent phases.
Finish that operation before starting the next accepted mutation for the environment.
Use bounded concurrency across environments and coalesce only internal duplicate reconcile wakeups.

## Consequences

Every accepted CLI mutation reaches success or failure instead of being superseded.
Restart recovery observes before acting and resumes from durable phase and ownership evidence.
External effects cannot be exactly-once, so every phase needs idempotency or a fail-closed ambiguity path.

## Alternatives Considered

Blind command replay duplicates effects after ambiguous failures.
Superseding accepted mutations violates request-order behavior.
A global queue blocks unrelated environments.
