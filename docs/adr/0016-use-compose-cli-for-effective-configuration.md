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
Render through a private streaming namespace, capture the canonical model in memory, map validated runtime paths back to original project semantics, and apply generated changes in memory.
Stream that one canonical model to lifecycle commands so they never reopen control files.
Stream credential-bearing runtime file inputs separately and never persist source or interpolated content.
Use the Docker Engine client only for observations, events, labels, and assigned ports.

## Consequences

Compose remains authoritative and ordinary Docker resources remain visible.
The release must enforce and test its minimum Compose version and JSON output compatibility.
Remote contexts are rejected because Codock's data plane is local.
Snapshot and project-directory behavior must pass real Compose tests for interpolation, relative paths, multiple files, and profiles on macOS and Linux.
The input adapter is a blocking spike: if supported Compose versions cannot consume the private streams or canonical lifecycle model without reopening control paths, implementation stops for an ADR revision rather than persisting credential-bearing snapshots.

## Alternatives Considered

`compose-go` does not own lifecycle behavior.
Engine-only orchestration reimplements Compose.
Shell command construction would expose project-controlled values to injection.
