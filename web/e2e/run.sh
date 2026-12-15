#!/usr/bin/env bash
# Runs a browser script (E2E_SCRIPT in web/e2e/, default the smoke test) against a throwaway stack: Postgres container, its own build of the
# server (go build -tags e2e, which allows the link preview test page) and the built frontend (vite
# preview with an /api proxy), all on random localhost ports. Everything is stopped and removed
# afterwards. Needs `npm run build` done before.
set -euo pipefail
cd "$(dirname "$0")/../.."

name=lanes-e2e-$$-$(date +%s)
api_port=$(shuf -i 20000-29999 -n 1)
web_port=$(shuf -i 30000-39999 -n 1)
pids=()
mkdir -p "$HOME/.cache/trello-work"
files_dir=$(mktemp -d "$HOME/.cache/trello-work/e2e-files.XXXXXX")
cleanup() {
  rm -rf "$files_dir" "$server_bin"
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  podman rm -f --volumes "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# Link previews fetch from this local page server, which only the e2e build (-tags e2e) may reach.
preview_port=$(shuf -i 40000-49999 -n 1)
server_bin="$HOME/.cache/trello-work/e2e-bin.$$"
go build -tags e2e -o "$server_bin" ./cmd/lanes

podman run -d --name "$name" -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD=test "${POSTGRES_IMAGE:-docker.io/library/postgres:17}" -c fsync=off >/dev/null
for _ in $(seq 120); do
  podman exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
  sleep 0.5
done
db_port=$(podman port "$name" 5432/tcp | sed 's/.*://')

DATABASE_URL="postgres://postgres:test@127.0.0.1:$db_port/postgres?sslmode=disable" \
  ATTACHMENTS_DIR="$files_dir" LANES_E2E_PREVIEW_ADDRESS="127.0.0.1:$preview_port" LISTEN_ADDR="127.0.0.1:$api_port" "$server_bin" serve >/dev/null 2>&1 &
pids+=($!)
(cd web && LANES_API="http://127.0.0.1:$api_port" exec node_modules/.bin/vite preview --host 127.0.0.1 --port "$web_port" >/dev/null 2>&1) &
pids+=($!)

for _ in $(seq 60); do
  curl -sf "http://127.0.0.1:$web_port/api/healthz" >/dev/null && break
  sleep 0.5
done

PREVIEW_PORT="$preview_port" BASE_URL="http://127.0.0.1:$web_port" node "web/e2e/${E2E_SCRIPT:-smoke.mjs}"
