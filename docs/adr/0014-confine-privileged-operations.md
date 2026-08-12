# Confine Privileged Operations

## Status

Proposed

## Context

Hosts-file updates, macOS loopback aliases, and listeners below port 1024 require authority unavailable to an ordinary user on supported hosts.
The release must not run the daemon or project parsing as root.

## Decision

Keep all daily control-plane and Docker work in the unprivileged daemon.
Use the host helper only for a fixed typed API and authenticate the installing UID through peer credentials.
Install the helper only through a signed native macOS installer or signed Linux system package anchored to Codock's documented release identity.
Let `codock setup` verify and activate that root-owned package installation, never copy root code from user-writable files.
Require a separate administrator-invoked install target for reviewed source builds.
Require one interactive administrator-authorized enrollment command to bind a new installation ID, one local UID, and one approved `127/8` loopback CIDR in a root-owned receipt before the runtime helper starts.
Pass approved low-port listener descriptors to the daemon rather than granting it a broad capability.

## Consequences

The privileged attack surface is limited and separately reviewable.
Daily commands do not prompt for elevation, though helper calls still execute narrow root code.
Packaging and source-build setup need separate authenticity rules and destructive tests.
Enrollment replacement requires receipt-verified uninstall and cannot be claimed by the first unprivileged caller.
Changing the authorized CIDR requires releasing allocations and a new administrator enrollment.

## Alternatives Considered

A root daemon and broad sudo or capability grants expose project-controlled parsing to root authority.
Repeated sudo prompts break normal workflow.
High substitute ports violate the release contract.
