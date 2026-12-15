# Configuration

Flags or environment variables of `lanes` (they apply to `serve` and `migrate`; `lanes mcp` takes only the two MCP variables below):

| Variable | Default | Meaning |
|----------|---------|---------|
| `DATABASE_URL` | required by `serve` and `migrate` | PostgreSQL connection URL |
| `LISTEN_ADDR` | `:8000` | Address the HTTP server listens on |
| `COOKIE_SECURE` | `false` | Mark the session cookie Secure (set `true` behind HTTPS) |
| `ATTACHMENTS_DIR` | `/var/lib/lanes/files` | Directory where uploaded files are stored |
| `MAX_UPLOAD_MB` | `25` | Initial largest accepted upload in megabytes. Instance admins change it (1 to 1024) in the server settings, and the stored value wins |
| `REGISTRATION_MODE` | `open` | Initial registration mode: `open`, `invite` or `admin`. Instance admins change it later in the server settings, and the stored value wins. The first account can always register |
| `REGISTRATION_OPEN` | `true` | Deprecated: `false` means `REGISTRATION_MODE=admin`; `REGISTRATION_MODE` wins when both are set |
| `SMTP_HOST` | empty | SMTP server for outgoing mail; mail is off while this, `SMTP_FROM_ADDRESS` or `PUBLIC_URL` is empty |
| `SMTP_PORT` | `587` | SMTP server port |
| `SMTP_TLS` | `starttls` | Connection security: `none`, `starttls` or `tls` (TLS from the start, usually port 465) |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | empty | SMTP login; no username means no authentication |
| `SMTP_FROM_ADDRESS`, `SMTP_FROM_NAME` | empty, `Lanes` | Sender of outgoing mail |
| `TRELLO_API_KEY` | empty | Initial Trello API key (of a Trello Power-Up) for importing whole Trello accounts. Instance admins change it under "Integrations" on the General tab of the server settings, and the stored value wins. Without a key, people paste their own key and token |
| `PUBLIC_URL` | empty | Address people reach Lanes at (`https://lanes.example.com`), the start of every link in a mail |
| `LANES_URL`, `LANES_TOKEN` | required by `lanes mcp` | Address of the Lanes instance and the API token the stdio MCP server uses (`--url`, `--token`); see [mcp.md](mcp.md) |

**Link previews.** A card whose title or description holds web addresses shows a preview (picture,
title, description, site). The server fetches the pages itself (only public addresses on ports 80
and 443, at most 60 pages per minute) and stores the pictures, so browsers never contact the
linked sites. Instance admins can turn the feature off on the General tab of the server settings
(`link_previews_enabled`, on by default). Previews are cached per board for 7 days (failures for
1 day). The pictures use the attachment directory; the cache may grow to `link_preview_cache_mb`
(1024 MB by default, also on the General tab), after which the least recently used pictures are
deleted. One board gets at most 100 new fetches per hour.

The SMTP variables and `PUBLIC_URL` are initial values: instance admins change them on the
"Email" tab of the server settings (with a "Send test mail" button), and the stored values win.
The SMTP password is write-only there (never shown again) and stored in plain text in the
database. Every user may make the server send 50 emails per hour (test mails, invite mails and admin
reset links), "Forgot password?" sends at most 3 mails per address and takes 20 requests per
client address and hour; the counts are kept in memory (a restart resets them). The client
address comes from the `X-Forwarded-For` header that nginx sets, so the server port must only be
reachable through the proxy (trusted-proxy settings come with the reverse proxy task).

**Trello account import.** With `TRELLO_API_KEY` (or the key in the server settings) people connect
their Trello account on "Import from Trello" and choose boards; without a key they paste their
own key and token; the page walks them through it ("Get a token" opens Trello's authorize page
for the pasted key). To get a key, create a Power-Up at trello.com/power-ups/admin, add the
address Lanes is served from as an allowed origin and copy its API key. The server calls
`api.trello.com` (and `trello-backgrounds.s3.amazonaws.com` and `images.unsplash.com` for board
photos) only. Tokens are kept encrypted for at most an hour and deleted when the import ends; the
encryption key is generated on first use and stored in the `server_settings` table. Attachment
files and board background photos are downloaded within the upload limit (`MAX_UPLOAD_MB`). The
import limits (two imports at a time, five starts per user and hour, 2 GiB of downloads per
import and 20 GiB per day) are
constants and assume one server process; the queue and the rate limit are kept in memory.

`-v` / `-vv` give more log output (the pod runs the server with `-vv`). `lanes migrate` only
applies the database migrations. `lanes mcp` is a client of the API and needs no database. The server
also serves MCP over HTTP at `/mcp` (bearer token); see [mcp.md](mcp.md).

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
