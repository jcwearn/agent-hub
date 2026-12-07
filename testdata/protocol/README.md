# Session protocol fixtures

The frames agent-host and the controller exchange over the session WebSocket,
one example of each shape. `agent-host/src/protocol.ts` decodes these in its
tests, and so will the controller's `internal/relay/protocol.go` (Phase 2.5),
so the two sides cannot drift apart unnoticed. `down-invalid.json` holds frames the host must
refuse.
