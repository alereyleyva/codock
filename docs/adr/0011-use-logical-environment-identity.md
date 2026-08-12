# Use Logical Project and Environment Identity

## Status

Proposed

## Context

One project can run from multiple worktrees or locations, and the same ports and service names must remain isolated.
Filesystem path alone is not a useful developer-facing identity.

## Decision

Identify an environment by explicit project slug plus environment slug, with `main` as the default.
Store an opaque internal ID and derive a deterministic, valid Compose project name separately.
Reject a tracked identity or generated hostname conflict at another root rather than silently hashing the public name.
Use the ordinary effective Compose project name for `main` when collision-free so ordinary Compose can reopen its default volumes.
Persist and report the explicit Compose project name for non-default environments.

## Consequences

Public names remain predictable, while internal and Docker identifiers can include collision-resistant suffixes.
The state store must retain project roots to explain identity conflicts.
Automatic Git inference remains outside this release.
An ordinary Compose escape hatch for a non-default environment uses its recorded `-p` value.

## Alternatives Considered

Absolute paths make moves and worktrees part of the public identity.
Silently changing public names makes endpoint discovery unpredictable.
Using only project slug prevents parallel environments.
