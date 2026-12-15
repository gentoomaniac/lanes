# Configuration

Flags or environment variables of `lanes` (they apply to `serve` and `migrate`):

| Variable | Default | Meaning |
|----------|---------|---------|
| `DATABASE_URL` | required | PostgreSQL connection URL |
| `LISTEN_ADDR` | `:8000` | Address the HTTP server listens on |
| `COOKIE_SECURE` | `false` | Mark the session cookie Secure (set `true` behind HTTPS) |
| `REGISTRATION_OPEN` | `true` | Let anyone register; the first account is always allowed |

`-v` / `-vv` give more log output (the pod runs the server with `-vv`). `lanes migrate` only
applies the database migrations.

## Deployment

- **podman pod** (`make up`): `deploy/pod.yaml` runs Postgres, the server and nginx in one pod;
  only nginx publishes port 8080. Data lives in the podman volume `lanes-pgdata`.
- **compose**: `docker compose up -d` pulls `ghcr.io/gentoomaniac/lanes-{server,web}:latest`
  (see [ci.md](ci.md)); `docker compose up -d --build` builds them from the checkout. Settings
  come from the environment or an `.env` file: `LANES_PORT` (default 8080),
  `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` (default `lanes`), `COOKIE_SECURE`,
  `REGISTRATION_OPEN`. Set a real `POSTGRES_PASSWORD` before the first start and
  `COOKIE_SECURE=true` behind HTTPS. Data lives in the named volume `pgdata`.
- **nginx** proxies to `LANES_SERVER_ADDR` (default `127.0.0.1:8000`, the pod; compose sets
  `server:8000`). Restart `web` after recreating `server` in compose.
