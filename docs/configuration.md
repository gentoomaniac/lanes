# Configuration

Flags or environment variables of `lanes` (they apply to `serve` and `migrate`):

| Variable | Default | Meaning |
|----------|---------|---------|
| `DATABASE_URL` | required | PostgreSQL connection URL |
| `LISTEN_ADDR` | `:8000` | Address the HTTP server listens on |
| `COOKIE_SECURE` | `false` | Mark the session cookie Secure (set `true` behind HTTPS) |
| `ATTACHMENTS_DIR` | `/var/lib/lanes/files` | Directory where uploaded files are stored |
| `MAX_UPLOAD_MB` | `25` | Initial largest accepted upload in megabytes. Instance admins change it (1 to 1024) in the server settings, and the stored value wins |
| `REGISTRATION_MODE` | `open` | Initial registration mode: `open`, `invite` or `admin`. Instance admins change it later in the server settings, and the stored value wins. The first account can always register |
| `REGISTRATION_OPEN` | `true` | Deprecated: `false` means `REGISTRATION_MODE=admin`; `REGISTRATION_MODE` wins when both are set |

`-v` / `-vv` give more log output (the pod runs the server with `-vv`). `lanes migrate` only
applies the database migrations.

## Deployment

- **podman pod** (`make up`): `deploy/pod.yaml` runs Postgres, the server and nginx in one pod;
  only nginx publishes port 8080. Data lives in the podman volume `lanes-pgdata`.
- **compose**: `docker compose up -d` pulls `ghcr.io/gentoomaniac/lanes-{server,web}:latest`
  (see [ci.md](ci.md)); `docker compose up -d --build` builds them from the checkout. Settings
  come from the environment or an `.env` file: `LANES_PORT` (default 8080),
  `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` (default `lanes`), `COOKIE_SECURE`,
  `REGISTRATION_MODE` (empty: falls back to `REGISTRATION_OPEN`, then `open`). Set a real `POSTGRES_PASSWORD` before the first start and
  `COOKIE_SECURE=true` behind HTTPS. Data lives in the named volume `pgdata`.
- **Files volume**: the server stores uploads in `ATTACHMENTS_DIR`. The pod mounts the host
  directory `~/.local/share/lanes/files` there (`DirectoryOrCreate`). The image runs as user
  65532, which rootless podman maps to a sub-uid that cannot write to a directory owned by the
  host user, so `make up` creates the directory and runs
  `podman unshare chown 65532:65532` on it (idempotent; `FILES_DIR` in the `Makefile` has to
  equal the `hostPath` in `deploy/pod.yaml`). Compose mounts the named volume `files`; the
  image's directory belongs to 65532, so a new named volume is writable. For a bind mount
  instead, make the host directory belong to uid 65532.
- **nginx** proxies to `LANES_SERVER_ADDR` (default `127.0.0.1:8000`, the pod; compose sets
  `server:8000`). Restart `web` after recreating `server` in compose. It allows request bodies
  of 1025 MB (`client_max_body_size`: the largest upload limit an admin can set plus the form
  overhead); the server enforces the actual limit.
