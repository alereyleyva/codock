# Use the Compose CLI for Effective Configuration

## Status

Proposed

## Context

Codock must respect interpolation, multiple files, profiles, extension fields, path resolution, and Compose merge semantics without implementing a partial Compose parser.

## Decision

Use the installed `docker compose` CLI for `config --format json`, `up`, and `down` with the same explicit context, project name, and ordered file list.
Open configured or conventionally discovered Compose files beneath the project root without following links and retain their bytes only in operation memory.
Recursively capture the static `include`, include environment/project-directory, `extends.file`, and interpolation environment-file control graph; reject dynamic or out-of-project control paths.
Disable automatic environment-file discovery and Compose input override variables.
Render through a private FIFO namespace, capture the canonical model in memory, map validated runtime paths back to original project semantics, and apply generated changes in memory.
Replace captured file-backed configs with Compose config `content` and file-backed secrets with Compose environment sources in the canonical model.
Pass secret values only in the Compose process environment.
Stream that canonical model to lifecycle commands so they never reopen control or runtime credential files.
Use the Docker Engine client only for observations, events, labels, and assigned ports.

## Consequences

Compose remains authoritative and ordinary Docker resources remain visible.
The release must enforce and test its minimum Compose version and JSON output compatibility.
Remote contexts are rejected because Codock's data plane is local.
Snapshot and project-directory behavior must pass real Compose tests for interpolation, relative paths, multiple files, profiles, config content, and environment-backed secrets on macOS and Linux.
Environment-backed secret sources are limited to 128 KiB and cannot contain NUL bytes; reject incompatible secret files before lifecycle execution.
The input adapter is a blocking release test: if a supported Compose version cannot consume the private streams or canonical lifecycle model without reopening control paths, that version is unsupported rather than falling back to credential-bearing temporary files.

## Alternatives Considered

`compose-go` does not own lifecycle behavior.
Engine-only orchestration reimplements Compose.
Shell command construction would expose project-controlled values to injection.
