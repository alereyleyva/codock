# Command reference

This reference matches the current CLI parsers and output contracts.
Codock has no global `--help` or `version` command in the current implementation.

## Common behavior

- Exit `0`: the requested result completed successfully.
- Exit `1`: an operation, diagnostic, or daemon connection failed.
- Exit `2`: arguments, project configuration, or protocol compatibility are invalid.
- Exit `3`: an environment operation completed in `degraded` state.
- Progress and errors go to standard error.
- JSON output is one value on standard output.
- Project-scoped commands use the nearest ancestor `codock.yaml`.
- Environment names default to `main` unless noted otherwise.

## `codock setup`

```text
codock setup [--json]
```

Previews host changes, verifies capabilities, and reconciles private paths, helper enrollment, the per-user daemon, resolver state, and listeners.
Run it as the normal user, not through `sudo`.
Only the fixed helper enrollment step may request elevation.

## `codock up`

```text
codock up [--env <name>] [--json]
```

Validates and starts the nearest project.
It waits for a terminal `ready`, `degraded`, or `failed` result.
`degraded` exits `3`; `failed` exits `1`.

## `codock down`

```text
codock down [--project <name>] [--env <name>] [--volumes|--forget] [--json]
```

Without `--project`, the command discovers the nearest manifest.
Use `--project` to select one tracked project after its source directory moved or was deleted.

The default preserves project data and retained identity.
`--volumes` deletes only currently verified, Codock-owned named volumes for the selected environment.
`--forget` performs a safe down, preserves data, then releases retained identity and endpoint allocation.
`--volumes` and `--forget` are mutually exclusive.

Source-less cleanup is allowed only with exact current ownership labels.
Source-less volume deletion is refused.

## `codock ps`

```text
codock ps [--project <name>] [--env <name>] [--json]
```

Lists tracked environments and stable endpoints.
Both filters are optional exact matches and can be combined.
Unlike project-scoped commands, `ps` does not default its environment filter to `main`.

The JSON result includes `compose_project_name`.
Record that name before uninstall or forget if you may need to start preserved data with ordinary Compose.

## `codock endpoint`

```text
codock endpoint <name> [--env <name>] [--format address|url|json|env]
```

The command discovers the current project and defaults to `address` format.
HTTP address output includes port 80, while URL output uses `http://<hostname>`.

A TCP endpoint needs a manifest `scheme` for URL output.
Without one, use `--format address`.
Environment format writes `CODOCK_<ENDPOINT>_HOST`, `CODOCK_<ENDPOINT>_PORT`, and a URL variable when a scheme exists.

## `codock doctor`

```text
codock doctor [--json]
```

Checks platform, architecture, Docker Engine, Compose, Docker context, daemon protocol, private permissions, helper state, loopback aliases, port 80, resolver, gateway, TCP forwarding, retained roots, endpoint reachability, and detectable VPN or rootless-Docker limits.
Warnings exit `0`.
Any failed check exits `1`.

## `codock uninstall`

```text
codock uninstall [--json]
```

Stops Codock-owned services and data-plane processes, removes receipt-verified host changes and generated artifacts, and preserves project data.
Modified or ambiguous artifacts are left in place and reported with a manual action.
Repeat the command after an interruption.

Read the [uninstall procedure](troubleshooting.md#uninstall-codock) before removing the package files.

## `codock daemon run`

```text
codock daemon run
```

Runs the per-user daemon in the foreground.
The package service normally owns this process.
Use the command directly only for development or when the platform service manager is unavailable.

For machine output shapes, see the [CLI contract](../specs/001-codock-local-orchestration/contracts/cli.md).
