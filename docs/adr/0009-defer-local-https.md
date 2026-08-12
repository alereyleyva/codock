# Defer Local HTTPS

## Status

Proposed

## Context

The first release contract requires stable local HTTP and explicitly defers trusted HTTPS and local certificate management.
Adding HTTPS would introduce a local certificate authority, private-key storage, platform trust installation, certificate issuance, and additional uninstall behavior.

## Decision

Serve HTTP on port 80 in this release and disable Caddy's automatic HTTPS.
Do not generate, trust, store, or remove local CA material.
Keep gateway and host-helper boundaries able to add explicit trust and certificate operations through a later specification and ADR revision.

## Consequences

The release does not claim secure-context browser behavior.
Its privileged and security-sensitive scope stays limited to required resolver, loopback, and listener operations.
Documentation and output must consistently advertise `http://`, not HTTPS.

## Alternatives Considered

Untrusted HTTPS creates browser warnings without meeting the product goal.
Shipping a trusted CA now expands scope beyond the approved release contract.
