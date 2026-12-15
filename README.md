<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <img alt="Lanes: self-hosted kanban boards for your team" src="docs/assets/banner.svg">
  </picture>
</p>

Lanes is a self-hosted kanban board for teams that want their boards on their own hardware.
Boards hold lists (lanes) of cards you drag around; cards carry labels, members, checklists,
due dates, Markdown descriptions and comments. Teams, personal and shared boards, light and
dark themes, a phone layout and live updates (everybody on a board sees changes at once) come
built in. It is one podman pod: Go, PostgreSQL and a React frontend behind nginx.

| Home | Board |
|------|-------|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/home-dark.png"><img alt="Home with personal and team boards" src="docs/assets/screenshots/home-light.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/board-dark.png"><img alt="A board with three lists" src="docs/assets/screenshots/board-light.png"></picture> |

| Card | Phone |
|------|-------|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/card-dark.png"><img alt="Card dialog with checklist and comments" src="docs/assets/screenshots/card-light.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/phone-dark.png"><img alt="The board on a phone" src="docs/assets/screenshots/phone-light.png" width="260"></picture> <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/phone-card-dark.png"><img alt="A card on a phone" src="docs/assets/screenshots/phone-card-light.png" width="260"></picture> |

The screenshots follow your GitHub theme. They were taken with `make e2e`.

## Status

Lanes is under active development; the queue is in [TASKS.md](TASKS.md).

| Feature | Status |
|---------|--------|
| Accounts, teams, personal and team boards, roles and permissions | Done |
| Lists and cards with drag and drop, labels, members, checklists, comments, due dates, covers | Done |
| Light and dark themes, board backgrounds, phone layout | Done |
| Live updates (Server-Sent Events fed by Postgres `LISTEN/NOTIFY`) | Done |
| Archive and restore, card search, board filter by label, member and due date | Done |
| Chat side panel with channels, threads, `#card` links and `@mentions` | In review |
| Card dependencies (blocks, relates to, parent of, with editable link types) | Planned |
| Activity log and notifications | Planned |
| Attachments | In progress |
| New card view (quick actions, activity, phone layout) | Planned |
| Registration modes (open, invite-only, admin-created) and server settings | In progress |
| External boards (the current "public" visibility, renamed) | Planned |
| Login via OIDC / SSO | Planned |
| SMTP email (invites, password reset, notifications) | Planned |
| Reverse proxy and TLS settings | Planned |
| CI: tests on every push, releases with binaries and ghcr images on `v*` tags | Done |
| Calendar and table views, templates, automation rules | Later |

## Quick start

You need podman.

```
git clone https://github.com/gentoomaniac/lanes.git
cd lanes
make up
```

This builds the images and starts the pod. Open `http://<this host>:8080`; the first account you
register becomes the instance admin. `make down` stops the pod and keeps the data (podman volume
`lanes-pgdata`); `make logs` follows the logs.

With Docker or another compose tool instead:

```
docker compose up -d --build
```

It serves on port 8080 too (`LANES_PORT` changes that). The default database password in
`docker-compose.yml` is for local testing only; set `POSTGRES_PASSWORD` for anything else.

## Development

```
make check   # go vet, tests against a throwaway Postgres container, frontend type check and build
make e2e     # browser smoke test with screenshots (needs Chrome)
make build   # bin/lanes
```

The frontend lives in `web/`; `npm run dev` serves it with an `/api` proxy to a local server.
To run the server by hand:

```
DATABASE_URL=postgres://user:pass@localhost:5433/lanes bin/lanes -vv serve
```

`lanes migrate` only applies the database migrations. Project rules for contributors and agents
are in [AGENTS.md](AGENTS.md).

## Architecture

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
Details and decisions are in [docs/design.md](docs/design.md).

## Configuration

Flags or environment variables of `lanes` (they apply to `serve` and `migrate`):

| Variable | Default | Meaning |
|----------|---------|---------|
| `DATABASE_URL` | required | PostgreSQL connection URL |
| `LISTEN_ADDR` | `:8000` | Address the HTTP server listens on |
| `COOKIE_SECURE` | `false` | Mark the session cookie Secure (set `true` behind HTTPS) |
| `REGISTRATION_OPEN` | `true` | Let anyone register; the first account is always allowed |

## Documentation

- [docs/design.md](docs/design.md): architecture, data model, API, decisions
- [docs/research.md](docs/research.md): research behind the feature set
- [docs/brand.md](docs/brand.md): logo, colours and artwork
- [docs/ci.md](docs/ci.md): CI workflows and how to cut a release
- [TASKS.md](TASKS.md): task queue; [QUESTIONS.md](QUESTIONS.md): open questions

## License

[MIT](LICENSE), copyright (c) 2026 Marco Siebecke.
