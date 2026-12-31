# office-visualization

Real-time status dashboard for studio AI agents: a lightweight in-memory Go WebSocket hub paired with a static TypeScript/Vite table UI.

Licensed under the [MIT License](./LICENSE).

## Repository Structure

```text
office-visualization/
├── backend/              # Thin stateless-on-disk Go WS hub (FROM scratch Docker image)
│   ├── cmd/server/
│   ├── internal/hub/
│   ├── go.mod
│   └── Dockerfile
├── frontend/             # Static Vite + TypeScript read-only dashboard (Cloudflare Pages)
│   ├── src/
│   ├── index.html
│   ├── package.json
│   ├── tsconfig.json
│   └── vite.config.ts
├── scripts/
│   └── mock-agent.mjs    # Local 3-agent simulator (Node 22+ built-in WebSocket)
├── PROTOCOL.md           # WebSocket JSON contract
└── LICENSE               # MIT License
```

## Local Development

### 1. Start the Go backend

```bash
cd backend
STUDIO_CONFIG_B64=$(printf '{"name":"Terrarium Interactive","links":[{"label":"GitHub","url":"https://github.com/Terrarium-Interactive"}]}' | base64 -w0) \
AGENT_SHARED_SECRET=dev-secret \
ALLOWED_ORIGINS='*' \
go run ./cmd/server
```

Health check:

```bash
curl http://localhost:8080/healthz
# ok
```

### 2. Start the frontend

```bash
cd frontend
npm install
npm run dev
```

Open the URL printed by Vite (by default `http://localhost:5173`). It connects to `ws://localhost:8080/ws/view`.

### 3. Run mock agents

Requires Node.js 22+:

```bash
AGENT_SHARED_SECRET=dev-secret node scripts/mock-agent.mjs
```

Optional environment variables for the mock script: `WS_URL` (default `ws://localhost:8080/ws/agent`), `CYCLE_MS` (default `2500`), `OFFLINE_MS` (default `4500`).

## Environment Variables

### Backend (`backend/`)

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `PORT` | No | `8080` | HTTP listen port |
| `AGENT_SHARED_SECRET` | **Yes** | — | Shared Bearer secret for `GET /ws/agent` (server refuses to start if empty) |
| `ALLOWED_ORIGINS` | No | same-origin | Comma-separated allowed `Origin` values for `GET /ws/view` (use `*` for local development) |
| `STUDIO_CONFIG_B64` | No | `{}` | Base64-encoded JSON object exposed as `studio` in `snapshot` messages (e.g. `{"name":"Studio","links":[{"label":"Site","url":"https://..."}]}`) |

### Frontend (`frontend/`)

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `VITE_WS_URL` | No | `ws://localhost:8080/ws/view` | Public WebSocket URL for the hub viewer endpoint |

## Testing & Verification

### Backend unit tests

```bash
cd backend
go test -race ./...
```

### Frontend production build

```bash
cd frontend
npm run build
```

Static assets are generated in `frontend/dist`.

## Deployment

### Backend (Docker)

```bash
docker build -t office-visualization-backend ./backend

docker run --rm -p 8080:8080 \
  -e AGENT_SHARED_SECRET=replace-me \
  -e ALLOWED_ORIGINS=https://office.example.com \
  office-visualization-backend
```

### Frontend (Cloudflare Pages)

Configure your Cloudflare Pages project with:
- **Root directory:** `frontend`
- **Build command:** `npm run build`
- **Build output directory:** `dist`
- **Environment variable:** `VITE_WS_URL=wss://your-hub.example.com/ws/view`

## Protocol

See [PROTOCOL.md](./PROTOCOL.md) for the complete WebSocket JSON specification and close codes.
