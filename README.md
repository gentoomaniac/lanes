<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <img alt="Lanes: self-hosted kanban boards for your team" src="docs/assets/banner.svg">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/gentoomaniac/lanes/actions/workflows/tests.yaml"><img alt="Tests" src="https://github.com/gentoomaniac/lanes/actions/workflows/tests.yaml/badge.svg?event=pull_request"></a>
  <a href="https://github.com/gentoomaniac/lanes/actions/workflows/releases.yaml"><img alt="Release build" src="https://github.com/gentoomaniac/lanes/actions/workflows/releases.yaml/badge.svg"></a>
  <a href="https://github.com/gentoomaniac/lanes/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/gentoomaniac/lanes?include_prereleases&sort=semver"></a>
  <a href="https://github.com/gentoomaniac/lanes/pkgs/container/lanes-server"><img alt="Container images on ghcr.io" src="https://img.shields.io/badge/images-ghcr.io-2496ED?logo=docker&logoColor=white"></a>
  <a href="go.mod"><img alt="Go 1.27" src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-blue"></a>
</p>

<p align="center">
  <b>Kanban boards on your own hardware.</b><br>
  Lists of cards you drag around, live for everyone on the board, with teams, chat, an API and an
  MCP server for agents. Two containers (a Go server and nginx with the React app) next to
  PostgreSQL.
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/board-dark.png">
    <img alt="A board with lists of cards" src="docs/assets/screenshots/board-light.png">
  </picture>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/card-dark.png"><img alt="A card with checklist and comments" src="docs/assets/screenshots/card-light.png" width="49%"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/home-dark.png"><img alt="Home with personal and team boards" src="docs/assets/screenshots/home-light.png" width="49%"></picture>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/phone-dark.png"><img alt="The board on a phone" src="docs/assets/screenshots/phone-light.png" width="24%"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/screenshots/phone-card-dark.png"><img alt="A card on a phone" src="docs/assets/screenshots/phone-card-light.png" width="24%"></picture>
</p>

<p align="center"><sub>Screenshots follow your GitHub theme; <code>make e2e</code> takes them.</sub></p>

## Who it's for

Lanes is for homelabs and small and medium-sized companies: one instance for a household, a club
or a company of up to about a thousand users (a few hundred active at once), run by one person.

It is not built for hosting providers or multi-tenant SaaS at scale: Lanes is one server process
next to one PostgreSQL database, with no sharding or horizontal scaling, and simple operation wins
over throughput beyond that size (see the [scale target](docs/design.md#scale-target)).

## What you get

**Boards and cards**
- Lists and cards with drag and drop, labels, members, checklists, due dates, covers and
  Markdown descriptions
- Comments, attachments with image previews, and link previews that Lanes fetches itself, so
  your browser never contacts the linked site
- Card links (blocks, relates to, parent of) with your own link types
- Emoji reactions on cards, comments and chat messages, shown on the board with a quick `+`
- Table and calendar views of every board, and one page with your cards across all boards
- Card search, a filter by label, member and due date, and an archive to restore from
- Board and card templates: mark a board or card as a template and start new ones from it

**People and access**
- Personal and team boards: every board has an owner, an account or a team
- Members edit, viewers read; visibility is members only, everyone on the instance, or anyone
  with the link, no login needed
- Login with a password, Google, GitHub or any OIDC provider; linked logins in the profile
- Avatars, invite links, registration modes (open, invite-only, admin-created), password reset
  by email, and "Sign out everywhere" for the breach case
- Bot accounts with their own API tokens and icons, shown together with their owner

**Working together**
- Live updates: everybody on a board sees changes at once
- A chat side panel with channels, threads, `#card` links, `@mentions`, files, pasted images and
  typing indicators
- A board activity view and a board log (lists, people, cards that come and go, settings), a notifications page for everything that concerns you, and desktop
  notifications for chat and card updates (HTTPS or localhost)

**Getting data in and out**
- Trello import, from a board's JSON export or a whole account through the Trello API, with
  photos and member mapping
- A JSON API with personal API tokens and an OpenAPI description at `/api/openapi.json`
- An [MCP server](docs/mcp.md) so agents can read and move your cards, over HTTP (`/mcp`) or
  stdio (`lanes mcp`)

**Look and feel**
- Light and dark mode, colour themes (presets or your own, shared by link), board photos and
  gradients, a phone layout
- Installable as an app on Android, with offline reading of the boards you opened

**Running it**
- Settings pages for users, boards, invites and the server, with an audit log, user activity and
  a per-user storage quota
- Password confirmation for risky changes like making a board public, login throttling, and
  HTTPS either behind a reverse proxy (`TRUSTED_PROXIES`) or served by Lanes itself
- Backup and restore (`make backup` for the podman pod), a clean shutdown, and Prometheus
  metrics
- Tests on every pull request; tagged releases ship binaries and images on ghcr.io

## What's next

Lanes is under active development. The next release, 0.6.0, brings settings pages in one layout,
colour themes per board, a "Recently viewed" row on the home page, and card numbers with board
slugs, so a card can be named `#LT-42` in chat and out loud. Later: syncing a board with GitHub
Projects, linked Trello boards, a personal inbox and automation rules. The full queue is in
[TASKS.md](TASKS.md).

## Quick start

You need podman.

```
git clone https://github.com/gentoomaniac/lanes.git
cd lanes
make up
```

This builds the images and starts them, with PostgreSQL, in one podman pod. Open
`http://<this host>:8080`; the first account you register becomes the instance admin. `make down`
stops the pod and keeps the data (podman volume `lanes-pgdata`); `make logs` follows the logs.

With Docker or another compose tool instead:

```
docker compose up -d --build
```

It serves on port 8080 too (`LANES_PORT` changes that). The default database password in
`docker-compose.yml` is for local testing only; set `POSTGRES_PASSWORD` for anything else.

To install Lanes as an app on Android (Chrome: "Install app"), serve it over HTTPS, for example
through a reverse proxy; see [Installable app](docs/design.md#installable-app).

## Documentation

- [Configuration](docs/configuration.md): settings and environment variables
- [Operations](docs/operations.md): upgrades, backup and restore
- [Agents through MCP](docs/mcp.md)
- [Architecture](docs/architecture.md) and [design decisions](docs/design.md)
- [Development](docs/development.md) and [CI and releases](docs/ci.md)
- [Everything in docs/](docs/README.md); open questions are in [QUESTIONS.md](QUESTIONS.md)

## License

[MIT](LICENSE), copyright (c) 2026 Marco Siebecke.
