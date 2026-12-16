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
pids=() # bash 4.4+ expands an empty array safely under set -u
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

# All three login providers are configured (they are never contacted: only the buttons show), so
# the login page is checked with its row of provider buttons.
DATABASE_URL="postgres://postgres:test@127.0.0.1:$db_port/postgres?sslmode=disable" \
  PUBLIC_URL="http://127.0.0.1:$web_port" OIDC_ISSUER="http://127.0.0.1:9/" OIDC_CLIENT_ID=e2e OIDC_NAME="Corporate SSO" \
  GOOGLE_CLIENT_ID=e2e GOOGLE_CLIENT_SECRET=e2e GITHUB_CLIENT_ID=e2e GITHUB_CLIENT_SECRET=e2e \
  ATTACHMENTS_DIR="$files_dir" LANES_E2E_PREVIEW_ADDRESS="127.0.0.1:$preview_port" LISTEN_ADDR="127.0.0.1:$api_port" "$server_bin" serve >"$files_dir/server.log" 2>&1 &
server_pid=$!
# exec makes the subshell's pid the pid of vite itself, so killing it stops vite.
(cd web && LANES_API="http://127.0.0.1:$api_port" exec node_modules/.bin/vite preview --host 127.0.0.1 --port "$web_port" >"$files_dir/web.log" 2>&1) &
web_pid=$!
pids=("$server_pid" "$web_pid")

fail_start() {
  echo "e2e: $1" >&2
  tail -n 20 "$files_dir/server.log" "$files_dir/web.log" >&2
  exit 1
}

# Through the web server's /api proxy, so one answer proves both the web server and the API are up.
# A process that died would otherwise leave us probing whatever else now listens on its port.
healthz="http://127.0.0.1:$web_port/api/healthz"
is_up=false
for _ in $(seq 120); do
  kill -0 "$server_pid" 2>/dev/null || fail_start "the server (API on :$api_port) exited"
  kill -0 "$web_pid" 2>/dev/null || fail_start "the web server (:$web_port) exited"
  if curl -sf --max-time 2 "$healthz" >/dev/null; then
    is_up=true
    break
  fi
  sleep 0.5
done
$is_up || fail_start "stack not up after 60s: $healthz does not answer (web server on :$web_port or API on :$api_port)"

PREVIEW_PORT="$preview_port" BASE_URL="http://127.0.0.1:$web_port" node "web/e2e/${E2E_SCRIPT:-smoke.mjs}"
