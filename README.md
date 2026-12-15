<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <img alt="Lanes: self-hosted kanban boards for your team" src="docs/assets/banner.svg">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/gentoomaniac/lanes/actions/workflows/tests.yaml"><img alt="Tests" src="https://github.com/gentoomaniac/lanes/actions/workflows/tests.yaml/badge.svg"></a>
  <a href="https://github.com/gentoomaniac/lanes/actions/workflows/releases.yaml"><img alt="Release build" src="https://github.com/gentoomaniac/lanes/actions/workflows/releases.yaml/badge.svg"></a>
  <a href="https://github.com/gentoomaniac/lanes/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/gentoomaniac/lanes?include_prereleases&sort=semver"></a>
  <a href="https://github.com/gentoomaniac/lanes/pkgs/container/lanes-server"><img alt="Container images on ghcr.io" src="https://img.shields.io/badge/images-ghcr.io-2496ED?logo=docker&logoColor=white"></a>
  <a href="go.mod"><img alt="Go 1.27" src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-blue"></a>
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
| Chat side panel with channels, threads, `#card` links and `@mentions` | Done |
| Card dependencies (blocks, relates to, parent of, with editable link types) | Done |
| Activity log and notifications | Done |
| Attachments (files, image previews, covers, board background photos) | Done |
| New card view (quick actions, activity, phone layout) | Planned |
| Registration modes (open, invite-only, admin-created) and server settings | Done |
| Board owners (account or team), editors and viewers, member teams, public and world-readable boards | Done |
| Login via OIDC / SSO | Planned |
| SMTP email (invites, password reset; notification mails planned) | Done |
| Reverse proxy and TLS settings | Planned |
| Trello importer (board JSON export or a whole account via the Trello API, with member mapping) | Done |
| API tokens and an OpenAPI description of the JSON API (`/api/openapi.json`) | Done |
| MCP server for agents (API tokens, `lanes mcp`, `/mcp`) | Done |
| Bot accounts | Planned |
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

## Documentation

More in [docs/](docs/README.md): [architecture](docs/architecture.md),
[configuration](docs/configuration.md), [agents through MCP](docs/mcp.md),
[development](docs/development.md),
[CI and releases](docs/ci.md), [design and decisions](docs/design.md). The task queue is in
[TASKS.md](TASKS.md), open questions in [QUESTIONS.md](QUESTIONS.md).

## License

[MIT](LICENSE), copyright (c) 2026 Marco Siebecke.
