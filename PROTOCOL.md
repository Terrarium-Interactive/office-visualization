# WebSocket Protocol

This document defines the JSON-over-WebSocket contract between agents, the Go hub backend, and read-only frontend viewers.

## Endpoints

| Method & Path | Audience | Authentication | Direction |
| --- | --- | --- | --- |
| `GET /healthz` | Probes / healthchecks | None | HTTP `200 OK` (`ok`) |
| `GET /ws/agent` | Studio AI agents | `Authorization: Bearer <AGENT_SHARED_SECRET>` | Agent -> Backend |
| `GET /ws/view` | Public web UI | None (origin-checked via `ALLOWED_ORIGINS`) | Backend -> Frontend (read-only) |

---

## Data Model: `AgentState`

```json
{
  "id": "dev-1",
  "name": "Alex",
  "role": "developer",
  "tier": "senior",
  "model": "claude-sonnet",
  "project_id": "game-alpha",
  "status": "working",
  "task": "Issue #42: Combat loop",
  "url": "https://github.com/org/game-alpha/issues/42",
  "connected_at": "2026-12-31T18:00:00Z",
  "updated_at": "2026-12-31T18:05:12Z"
}
```

### Allowed `status` values

- `idle`
- `working`
- `testing`
- `handoff`
- `needs_human`
- `blocked`

Timestamps (`connected_at`, `updated_at`) are always assigned by the server in UTC RFC3339 format.

---

## Agent -> Backend (`GET /ws/agent`)

### Connection & Limits

- **Authentication:** `Authorization: Bearer <AGENT_SHARED_SECRET>` header verified during the HTTP upgrade handshake using constant-time comparison (`crypto/subtle.ConstantTimeCompare`). Failed auth returns HTTP `401 Unauthorized`.
- **Lifecycle:** One WebSocket connection maps to one agent. Disconnecting automatically removes the agent from in-memory state and broadcasts `agent_remove` to viewers.
- **Frame size limit:** `16 KiB` (`16384` bytes) maximum per incoming message.
- **Heartbeat:** Server sends WebSocket `Ping` frames every `30s` and expects a `Pong` within `10s`. Timed-out sockets are closed and the agent is removed.

### 1. `init` (required first message)

Must be the very first message sent after connecting.

```json
{
  "type": "init",
  "agent": {
    "id": "dev-1",
    "name": "Alex",
    "role": "developer",
    "tier": "senior",
    "model": "claude-sonnet",
    "project_id": "game-alpha"
  }
}
```

Behavior:
- `agent.id` must be non-empty (after trimming whitespace).
- Server initializes `status` to `"idle"`, `task` and `url` to `""`, and sets `connected_at` and `updated_at` to the current UTC timestamp.
- If another connection with the same `agent.id` is already active, the server replaces it in memory and closes the old socket with code `4003` (without emitting a spurious `agent_remove`).
- If the first message has any `type` other than `"init"`, the server closes the socket with code `4001`.

### 2. `update` (partial patch)

Sent any number of times after `init` to update mutable agent fields:

```json
{
  "type": "update",
  "status": "working",
  "project_id": "game-alpha",
  "task": "Issue #42: Combat loop",
  "url": "https://github.com/org/game-alpha/issues/42"
}
```

Partial-patch semantics:
- Omitted fields preserve their previous values.
- Providing `null` or `""` for `project_id`, `task`, or `url` clears that field to `""`.
- Providing `status` validates it against the allowed statuses list (`null`, `""`, or unknown statuses are rejected with code `4002`).
- Server updates `updated_at` (preserving `connected_at`) and broadcasts `agent_upsert` to all viewers.

---

## Backend -> Frontend (`GET /ws/view`)

- Public, strictly read-only endpoint. Any data message sent by a viewer closes the socket with `1008` (`StatusPolicyViolation`).
- Server sends WebSocket `Ping` frames every `30s` with a `10s` `Pong` timeout.
- Slow viewers whose outbound buffer fills up are disconnected with code `4008` so they cannot stall other viewers.

### 1. `snapshot`

Sent immediately upon connecting:

```json
{
  "type": "snapshot",
  "studio": {
    "name": "Studio",
    "links": [
      { "label": "GitHub", "url": "https://github.com/Terrarium-Interactive" }
    ]
  },
  "agents": []
}
```

`studio` is populated from `STUDIO_CONFIG_B64` (defaults to `{}`). `agents` is always a JSON array (`[]` when empty).

### 2. `agent_upsert`

Broadcast whenever an agent completes `init` or sends a valid `update`:

```json
{
  "type": "agent_upsert",
  "agent": {
    "id": "dev-1",
    "name": "Alex",
    "role": "developer",
    "tier": "senior",
    "model": "claude-sonnet",
    "project_id": "game-alpha",
    "status": "working",
    "task": "Issue #42: Combat loop",
    "url": "https://github.com/org/game-alpha/issues/42",
    "connected_at": "2026-12-31T18:00:00Z",
    "updated_at": "2026-12-31T18:05:12Z"
  }
}
```

### 3. `agent_remove`

Broadcast when an agent disconnects (or times out on Ping/Pong) without being replaced:

```json
{
  "type": "agent_remove",
  "agent_id": "dev-1"
}
```

---

## WebSocket Close Codes

| Code | Endpoint | Meaning |
| --- | --- | --- |
| `1008` | `/ws/view` | Viewer sent an unexpected data message (endpoint is read-only) |
| `4001` | `/ws/agent` | First message was not `init` |
| `4002` | `/ws/agent` | Malformed JSON, missing `agent.id`, invalid `status`, or unexpected message type after `init` |
| `4003` | `/ws/agent` | Replaced by a newer connection with the same `agent.id` |
| `4008` | `/ws/view` | Viewer send buffer overflow (slow consumer disconnected) |
