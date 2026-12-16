#!/usr/bin/env bash
# Runs a browser script (E2E_SCRIPT in web/e2e/, default the smoke test) against a throwaway stack: Postgres container, its own build of the
# server (go build -tags e2e, which allows the link preview test page) and the built frontend (vite
# preview with an /api proxy), all on free localhost ports. Everything is stopped and removed
# afterwards. Needs `npm run build` done before.
set -euo pipefail
cd "$(dirname "$0")/../.."

name=lanes-e2e-$$-$(date +%s)
# Three ports the kernel just handed out (all held at once, so they differ), instead of random
# picks that can collide with a parallel run in another worktree.
read -r api_port web_port preview_port < <(node -e '
const net = require("net");
const servers = [0, 1, 2].map(() => net.createServer().listen(0, "127.0.0.1"));
Promise.all(servers.map((s) => new Promise((ready) => s.on("listening", ready)))).then(() => {
  console.log(servers.map((s) => s.address().port).join(" "));
  servers.forEach((s) => s.close());
});')
pids=()
server_bin=
files_dir=
mkdir -p "$HOME/.cache/trello-work"
files_dir=$(mktemp -d "$HOME/.cache/trello-work/e2e-files.XXXXXX")
cleanup() {
  rm -rf "$files_dir" "$server_bin"
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  podman rm -f --volumes "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# Link previews fetch from the local page server on $preview_port, which only the e2e build
# (-tags e2e) may reach.
server_bin="$HOME/.cache/trello-work/e2e-bin.$$"
go build -tags e2e -o "$server_bin" ./cmd/lanes

podman run -d --name "$name" -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD=test "${POSTGRES_IMAGE:-docker.io/library/postgres:17}" -c fsync=off >/dev/null
for _ in $(seq 120); do
  podman exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
  sleep 0.5
done
if ! podman exec "$name" pg_isready -q -h 127.0.0.1 -U postgres; then
  echo "e2e: Postgres container $name not ready after 60s" >&2
  exit 1
fi
db_port=$(podman port "$name" 5432/tcp | sed 's/.*://')

DATABASE_URL="postgres://postgres:test@127.0.0.1:$db_port/postgres?sslmode=disable" \
  ATTACHMENTS_DIR="$files_dir" LANES_E2E_PREVIEW_ADDRESS="127.0.0.1:$preview_port" LISTEN_ADDR="127.0.0.1:$api_port" "$server_bin" serve >/dev/null 2>&1 &
pids+=($!)
(cd web && LANES_API="http://127.0.0.1:$api_port" exec node_modules/.bin/vite preview --host 127.0.0.1 --port "$web_port" >/dev/null 2>&1) &
pids+=($!)

# Through the web server's /api proxy, so one answer proves both the web server and the API are up.
healthz="http://127.0.0.1:$web_port/api/healthz"
for _ in $(seq 120); do
  curl -sf "$healthz" >/dev/null && break
  sleep 0.5
done
if ! curl -sf "$healthz" >/dev/null; then
  echo "e2e: stack not up after 60s: $healthz does not answer (web server on :$web_port or API on :$api_port)" >&2
  exit 1
fi

PREVIEW_PORT="$preview_port" BASE_URL="http://127.0.0.1:$web_port" node "web/e2e/${E2E_SCRIPT:-smoke.mjs}"
