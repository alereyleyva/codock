# Use dev.test for Local Names

## Status

Proposed

## Context

Codock needs deterministic names that cannot collide with public DNS and should not interfere with multicast DNS.

## Decision

Use `dev.test` as the default domain.
Generate exact hostnames from project, environment, and endpoint slugs according to the release contract.

## Consequences

`.test` and its subdomains are reserved for testing and cannot become public DNS names.
Explicit local resolver integration is still required.

## Alternatives Considered

`.local` is reserved for multicast DNS and can conflict with mDNS behavior.
A proprietary top-level name lacks the standards-based reservation.
