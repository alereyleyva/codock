# Use SQLite for Durable State

## Status

Proposed

## Context

Codock must persist related projects, environments, endpoint allocations, desired generations, operation progress, ownership evidence, and schema migrations.
Only one per-user daemon writes this state.

## Decision

Use SQLite through `modernc.org/sqlite`.
Enable foreign keys, WAL, full synchronous commits, and finite busy handling.
Embed forward-only ordered migrations and run them before serving clients.

## Consequences

Codock gets transactional relational state and direct inspectability without CGO.
The driver and its matching dependencies need pinning and native release-target tests.
Transactions must remain short and never span external work.

## Alternatives Considered

bbolt is durable but moves relational constraints and migrations into application code.
JSON snapshots do not provide safe multi-entity transactions.
`mattn/go-sqlite3` complicates cross-compilation through CGO.
