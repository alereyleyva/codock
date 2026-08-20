# Host Helper Contract

`codock-host-helper` is the only privileged Codock component.
It is installed through a trusted platform package, enrolled during explicit setup, and activated on demand by the operating-system service manager.
Its API is private and versioned.

## Security boundary

The helper:

- authenticates the connecting process with kernel peer credentials;
- accepts only the UID recorded during setup;
- accepts typed JSON with strict unknown-field rejection and small request limits;
- accepts no shell commands, executable paths, project paths, arbitrary file paths, raw hosts-file content, Docker access, or environment-variable maps;
- validates all hostnames, loopback addresses, ports, installation IDs, generations, and receipt ownership independently;
- stores root-owned receipts outside user-writable directories;
- serializes its own mutations and rejects stale generations.

## Installation and upgrade

The main `codock` process never installs root code or runs project discovery and normal setup logic as root.

Release installation uses an independent platform trust root:

- macOS uses a signed native installer and helper anchored to the documented Codock Developer ID identity.
- Linux uses a signed system package verified by the package manager and Codock release signing key.
- The package installs a fixed root-owned executable and service definition and records their ownership.
- `codock setup` only verifies and activates an already trusted installation.
- Upgrade and removal use the same signed package channel.
- Standalone archives report that helper-backed features are unavailable until the trusted package is installed.
- Source builds require a separate administrator-invoked install target from reviewed source; `codock setup` never copies the unsigned build into a privileged destination.

Setup refuses a writable helper or service definition, unexpected link, untrusted signer/package record, unsupported protocol, or installation-identity mismatch.

## Enroll installation

Enrollment is a one-time bootstrap command on the root-owned helper executable, not a runtime-socket request:

```text
codock-host-helper enroll --installation <opaque-id> --uid <local-uid> --loopback-cidr <127/8-cidr>
```

The command requires interactive operating-system administrator authorization and displays the target UID, installation ID, loopback CIDR, helper path, and authority before approval.
It accepts no project paths, hostnames, ports, or project values, and accepts only an IPv4 CIDR inside `127.0.0.0/8` after excluding system-reserved addresses.
It verifies that the UID names a local account, creates the root-owned installation receipt atomically with the approved CIDR, and refuses to replace an existing enrollment.
Changing the authorized UID requires uninstalling the existing enrollment through receipt-verified cleanup and performing a new authorized enrollment.
Changing the CIDR requires releasing active allocations, uninstalling the existing enrollment through receipt-verified cleanup, and performing a new authorized enrollment.
The runtime service and socket are enabled only after enrollment succeeds.

## Reconcile hosts records

```text
POST /v1/hosts/reconcile
```

```json
{
  "installation_id": "01J...",
  "generation": 12,
  "records": [
    {
      "address": "127.0.0.1",
      "hostname": "payments.dev.test"
    },
    {
      "address": "127.80.20.14",
      "hostname": "db.payments.dev.test",
      "listener_id": "endpoint:01J...",
      "public_port": 5432,
      "transport": "tcp"
    }
  ]
}
```

HTTP records omit listener metadata and resolve to `127.0.0.1` for the shared gateway.
TCP records require an opaque endpoint listener ID, public port, and `tcp` transport.
The helper accepts only exact `.dev.test` names whose labels match the release slug grammar and only IPv4 loopback addresses inside the configured Codock ranges.
It rejects a requested name that conflicts with an external hosts entry.

Response:

```json
{
  "receipt_id": "01J...",
  "generation": 12,
  "changed": true,
  "content_digest": "sha256:..."
}
```

The helper preserves all bytes outside its installation-marked block.
It uses a locked, descriptor-relative, metadata-preserving, same-filesystem atomic replacement and fails closed on malformed markers, metadata it cannot preserve, or detected concurrent changes.

## Reconcile loopback aliases

```text
POST /v1/loopback/reconcile
```

```json
{
  "installation_id": "01J...",
  "generation": 7,
  "addresses": ["127.80.20.14", "127.80.31.9"]
}
```

On macOS, the helper reconciles exact `/32` aliases on `lo0`.
On Linux, this call normally verifies the loopback route and records no aliases unless a validated platform adapter requires them.
It never modifies a non-loopback interface or a route outside the configured Codock CIDR.

## Acquire listener

```text
POST /v1/listeners/acquire
```

```json
{
  "installation_id": "01J...",
  "generation": 14,
  "listener_id": "http-gateway",
  "purpose": "http_gateway",
  "address": "127.0.0.1",
  "port": 80,
  "transport": "tcp"
}
```

For a low-port TCP endpoint, the request also supplies `hostname`, `listener_id` is `endpoint:<opaque-endpoint-id>`, and `purpose` is `tcp_endpoint`.
The helper accepts it only when its current root-owned hosts receipt at the same generation authorizes that exact listener ID, `.dev.test` hostname, address, port, and transport, and its alias receipt records the address when the platform requires one.
HTTP gateway requests are limited to `127.0.0.1:80`; TCP endpoint requests are limited to exact endpoint receipts in the configured Codock loopback CIDR.
The helper validates that the exact address is loopback, the listener purpose is recognized, and the requesting UID owns the installation.
It binds without wildcard addresses or port reuse and returns the open descriptor through platform descriptor passing.
The response metadata identifies the listener ID, bound address, port, transport, and receipt ID.
After successful descriptor transfer, the helper closes its copy and does not proxy application bytes.
The daemon receives only the requested socket, not a general low-port binding capability.

Unprivileged ports are normally acquired directly by the daemon, not through this route.

## Inspect installation

```text
GET /v1/installations/{installation_id}
```

Returns the helper version, protocol version, install mode, authorized UID, approved loopback CIDR, and current hosts and loopback generations.
It never returns original hosts-file content or other users' data.

```json
{
  "helper_version": "1.0.0",
  "protocol_version": 1,
  "install_mode": "release",
  "authorized_uid": 501,
  "loopback_cidr": "127.80.0.0/16",
  "current_generations": {
    "hosts": 12,
    "loopback": 12
  }
}
```

## Uninstall

```text
POST /v1/installations/{installation_id}/uninstall
```

```json
{
  "generation": 20
}
```

The helper removes only artifacts proven by a root-owned receipt and matching current identity or content.
For `/etc/hosts`, it removes the exact current managed block while preserving later external edits.
A modified, duplicate, malformed, or unreceipted artifact is reported as a conflict with a manual recovery action and is not overwritten.
The operation is resumable and removes the receipt last.

## Error envelope

```json
{
  "error": {
    "code": "hosts_external_conflict",
    "message": "payments.dev.test already has a non-Codock hosts entry.",
    "resource": "payments.dev.test",
    "remediation": "Remove or change the external mapping, then retry setup."
  }
}
```

Authorization, path-safety, ownership, metadata-preservation, and generation failures are terminal until the stated condition changes.
