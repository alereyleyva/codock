# Use Generated Compose Overrides

## Status

Proposed

## Context

Existing projects may publish fixed host ports that collide across environments.
Codock must replace managed bindings without modifying project-owned Compose files or reproducing Compose merge semantics.

## Decision

Use generated Compose files in Codock-owned state directories.
Require Compose 2.24.4 or newer and use `!override` to replace each affected service's complete port list while preserving unrelated publications.
Render and validate the final effective model before `up`.
Reject a selected project with any undeclared wildcard or non-loopback publication instead of silently changing it.

## Consequences

Project files remain byte-for-byte unchanged and inspectable generated configuration records Codock's changes.
The release has an enforceable Compose version floor and needs compatibility tests across supported versions.
Users must declare a host-published service as a managed endpoint or make its source binding loopback-only before Codock starts it.

## Alternatives Considered

Normal list merge can retain conflicting ports.
Two-file `!reset` support broadens the compatibility matrix.
Editing source files violates reversibility.
