# Lanes

A self-hosted kanban board app in the style of Trello: teams, personal and shared boards,
lists (lanes) and cards with drag and drop, labels, checklists, comments, due dates and themes.
Go backend, PostgreSQL, React frontend, all in one podman pod behind nginx.

- Research: [docs/research.md](docs/research.md)
- Design and decisions: [docs/design.md](docs/design.md)
- Open questions: [QUESTIONS.md](QUESTIONS.md)
- Task queue: [TASKS.md](TASKS.md)

## Run

Needs podman. `make up` builds the images and starts the pod, then open `http://<this host>:8080`.
The first account you register becomes the instance admin. `make down` stops it (data is kept
in the podman volume `lanes-pgdata`); `make logs` follows the logs.

Development: `make check` runs `go vet`, the tests against a throwaway Postgres container and
the frontend type check and build (`make web-check`); `make build` builds `bin/lanes`. The
frontend lives in `web/` (`npm run dev` serves it with an `/api` proxy to a local server);
`make e2e` runs a browser smoke test with screenshots (needs Chrome). To run the server by hand:

```
DATABASE_URL=postgres://user:pass@localhost:5433/lanes bin/lanes -vv serve
```

`lanes migrate` only applies the database migrations. Settings (environment variable or flag):
`DATABASE_URL`, `LISTEN_ADDR` (default `:8000`), `COOKIE_SECURE` (default `false`),
`REGISTRATION_OPEN` (default `true`).
