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

nginx serves the single-page app and proxies `/api` to the Go server, which talks to Postgres
with hand-written SQL (`pgx`). Sessions are cookies, mutating requests need an
`X-Requested-With` header. Board changes go out to browsers as Server-Sent Events, fed by
Postgres `NOTIFY`, so several server instances would work too. Only nginx publishes a port.
Details and decisions are in [design.md](design.md): data model, permissions, API, live
updates and the plans for upcoming features.

## Frontend layout

`web/src`: `api.ts` (typed fetch wrapper, CSRF header, 401 handling), `session.tsx` (current
user, theme), `types.ts` (API shapes), `components/` (shared widgets: dialog, popover, inline
edit, composer, avatar, card picker), `pages/` (routes), `board/` (board view and card dialog)
and `chat/` (chat panel). State is plain React state; the board page holds the board view and
applies optimistic updates itself. `deploy/Containerfile.web` builds it in a node stage and
nginx serves `web/dist`.
