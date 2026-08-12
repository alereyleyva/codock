# Use a Managed Hosts Block for the First Resolver

## Status

Proposed

## Context

The first release needs exact dynamic names, including separate loopback addresses for same-port TCP endpoints.
The supported Linux distributions do not share one local split-DNS control path.

## Decision

Reconcile one installation-identified block in the system hosts file through the privileged host helper.
The daemon sends the full desired `.dev.test` record set.
The helper performs strict validation, preserves all external content and metadata, and records root-owned recovery receipts.

## Consequences

Normal clients can resolve explicit Codock names without a custom network client.
Daily name changes invoke a narrow privileged component, though the CLI and daemon remain under the current user and require no repeated elevation.
Direct-DNS and DNS-over-HTTPS clients can bypass hosts resolution and are outside the guarantee.

## Alternatives Considered

A local DNS server is cleaner dynamically but needs several Linux resolver adapters in the first release.
Pre-registering records cannot cover future projects and environments.
Prompting on every update breaks daily UX.
