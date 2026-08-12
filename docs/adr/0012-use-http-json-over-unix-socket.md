# Use HTTP and JSON over a Unix Socket

## Status

Proposed

## Context

The CLI needs a private, versioned, inspectable protocol for unary requests and long-running operation polling.
The protocol does not need remote access.

## Decision

Use typed JSON over HTTP/1.1 on a private Unix domain socket.
Negotiate protocol ranges through an unversioned handshake and place resources under `/v1`.
Authorize through private path ownership and platform peer credentials.

## Consequences

The implementation mostly uses Go's standard library and can be debugged without a specialized client.
Codock owns compatibility testing and strict request decoding.
Socket path length, stale socket cleanup, and per-platform runtime paths require tests.

## Alternatives Considered

ConnectRPC is appropriate if generated schemas or streaming become necessary.
gRPC adds HTTP/2 and code generation without current value.
Direct database access violates daemon ownership of mutations.
