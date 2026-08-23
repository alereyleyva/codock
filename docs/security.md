# Security and data safety

Codock manages local development services.
It is not a production ingress, secrets manager, or network isolation boundary for untrusted code.

## Local control plane

The CLI talks to a per-user daemon over a Unix socket, not a TCP control port.
Private directories use mode `0700`; private files and sockets use mode `0600`.
The daemon checks the local peer identity where the operating system exposes it.

Another unprivileged local account must not be able to call the daemon or read its state.
Do not loosen these permissions to share one Codock installation between accounts.

The privileged helper has a narrow host-networking role.
Setup previews each change and elevates only the fixed enrollment command for the package-owned helper.
Daily project commands run as the current user.
The runtime helper validates its root-owned enrollment and runtime directories before opening its fixed Unix socket.
The socket is owned by the enrolled user with mode `0600`, while clients require a root-owned non-writable parent and authenticate the root server peer where the platform exposes credentials.

On macOS, setup checks the helper's Developer ID requirement, Team ID, Installer receipts, version, owner, and mode.
On Linux, APT verifies signed repository metadata during installation; setup then checks `dpkg` ownership, package status, version, owner, and mode for the installed helper and systemd unit.
The embedded APT fingerprint identifies the intended release authority but is not proof of package provenance by itself.
Install Linux releases only through the documented `signed-by` APT source.
The systemd unit uses a read-only filesystem sandbox except for Codock state, runtime state, and `/etc`, where atomic hosts-file replacement needs a sibling temporary file.
Its capability set is limited to assigning the enrolled user to the helper socket and binding low ports.

## Network exposure

Managed Docker publications bind to loopback.
Stable HTTP and TCP listeners are intended to be reachable only from the local machine.
Remote Docker contexts are rejected.

HTTP uses plaintext port 80 in this release.
There is no local HTTPS or certificate management, so do not send production credentials through Codock endpoints.
A VPN or local routing change can interfere with the managed `127.80.0.0/16` range; run `codock doctor` after network changes.

Local-only behavior still needs release-host and external-peer validation on most matrix rows.
See [release support](release-support.md) before relying on it.

## Project input

Codock reads the nearest `codock.yaml` and the effective Compose control graph beneath the project root.
Control paths must be static, project-relative, and non-symlinked.
Dynamic, traversing, out-of-project, oversized, and control-character inputs are rejected.

Compose source and environment input are captured through private streams.
Generated overrides contain routing and ownership metadata, not copied project credentials.
Codock does not modify Compose files, `.env`, or application source.

Project containers remain ordinary Docker resources.
Codock does not inject the Docker socket or another control path into them.
Anyone who can already control the user's Docker daemon still has Docker's normal host-level authority.

Codock sends no telemetry and core operation does not require an analytics service.
Docker image pulls and project applications may still use the network.

## Credentials

Keep credentials in project-owned Compose inputs or another tool you control.
Endpoint output contains location metadata only.
Codock rejects credential-shaped endpoint metadata and redacts credential-like diagnostic and log text, but that is not a substitute for using development-only secrets.

## Data safety

`codock down` is the safe default.
It removes active environment resources while preserving named volumes, bind mounts, external volumes, identity, and stable endpoint allocation.

`codock down --volumes` is destructive.
Before removal, Codock requires a durable ownership claim and rechecks the current Docker labels for the installation, environment, Compose project, Compose volume, and random ownership token.
Missing, mismatched, external, bind-mounted, or ambiguous data is preserved.
The validated Compose source must still be available.

`codock down --forget` preserves data but releases the tracked identity and endpoint allocation after cleanup.
It cannot be combined with `--volumes`.
Save the `compose_project_name` from `codock ps --json` if you need ordinary Compose access to retained volumes later.

Codock has no backup command.
Back up important databases with their native tools or a tested Docker volume backup before any destructive command.
Never treat ownership checks as a backup.

## Uninstall safety

`codock uninstall` preserves project source, bind mounts, external volumes, and retained project volumes.
It removes a host artifact only when its receipt and current contents prove ownership.
Modified or ambiguous files remain and are reported for manual review.

Release uninstall leaves package-owned binaries, plist or systemd units, and application files intact.
Installer or APT removes those files afterward.

Run the command before removing package files so the trusted helper and receipts are still available.
See [uninstall Codock](troubleshooting.md#uninstall-codock).
