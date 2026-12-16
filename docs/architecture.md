# Architecture

```mermaid
flowchart LR
  browser -->|":8080"| nginx
  subgraph pod["podman pod"]
    nginx -->|"/"| spa["static React SPA"]
    nginx -->|"/api/*"| server["lanes server (Go, :8000)"]
    server --> pg[("PostgreSQL 17")]
  end
```

Lanes is two images: the Go server (`lanes-server`) and nginx with the built app (`lanes-web`),
next to PostgreSQL. `make up` runs all three in one podman pod and compose runs three containers.
On Kubernetes they would be separate workloads (two Deployments and a database): nginx is the
public entry point and serves the app, which suits neither an init container (it runs once and
exits) nor a sidecar (it would share the server's lifecycle and scaling).

nginx serves the single-page app and proxies `/api` to the Go server, which talks to Postgres
with hand-written SQL (`pgx`). Sessions are cookies, mutating requests need an
`X-Requested-With` header. Board changes go out to browsers as Server-Sent Events, fed by
Postgres `NOTIFY`. Lanes runs as one server process. Only nginx publishes a port. Details and
decisions are in [design.md](design.md): data model, permissions, API, live updates and the plans
for upcoming features.

## Frontend layout

`web/src`: `api.ts` (typed fetch wrapper, CSRF header, 401 handling), `session.tsx` (current
user, theme), `types.ts` (API shapes), `components/` (shared widgets: dialog, popover, inline
edit, composer, avatar, card picker), `pages/` (routes), `board/` (board view and card dialog)
and `chat/` (chat panel). State is plain React state; the board page holds the board view and
applies optimistic updates itself. `deploy/Containerfile.web` builds it in a node stage and
nginx serves `web/dist`.
