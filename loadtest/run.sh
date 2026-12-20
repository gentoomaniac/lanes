#!/usr/bin/env bash
# Load test of Lanes at its scale target (docs/load-test.md). Starts a throwaway pod (Postgres
# with pg_stat_statements and the server, built from this working tree), seeds a thousand people
# and three thousand boards, ramps up to 600 people with k6 while a Go client holds their event
# streams, samples CPU, memory, the connection pool and Postgres, then writes report.md next to
# the raw results and removes everything it started.
#
# Never touches the running app: its own pod name, random free localhost ports, no shared volume.
# One run takes about 12 minutes, 11 of them under load.
#
# Settings (environment): LOAD_STAGES (the ramp), SERVER_CPUS, SERVER_MEMORY, POSTGRES_CPUS,
# POSTGRES_MEMORY, LOAD_AVERAGE_MAX (wait while the host is busier), RESULTS_DIR.
set -euo pipefail
cd "$(dirname "$0")/.."

K6_IMAGE=${K6_IMAGE:-docker.io/grafana/k6:1.5.0}
POSTGRES_IMAGE=${POSTGRES_IMAGE:-docker.io/library/postgres:17}
LOAD_STAGES=${LOAD_STAGES:-30s:100,60s:100,30s:200,60s:200,30s:300,120s:300,30s:400,60s:400,30s:500,60s:500,30s:600,90s:600,30s:0}
SERVER_CPUS=${SERVER_CPUS:-4}
SERVER_MEMORY=${SERVER_MEMORY:-2g}
POSTGRES_CPUS=${POSTGRES_CPUS:-4}
POSTGRES_MEMORY=${POSTGRES_MEMORY:-3g}
LOAD_AVERAGE_MAX=${LOAD_AVERAGE_MAX:-8}

run_id=lanes-load-$$-$(date +%s)
RESULTS_DIR=${RESULTS_DIR:-$HOME/.cache/trello-work/load-test/$run_id}
mkdir -p "$RESULTS_DIR"
chmod 700 "$RESULTS_DIR"
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  podman rm -f "$run_id-k6" >/dev/null 2>&1 || true
  podman pod rm -f "$run_id" >/dev/null 2>&1 || true
  podman rmi -f "localhost/$run_id-server" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "loadtest: results in $RESULTS_DIR"
go build -o "$RESULTS_DIR/seed" ./loadtest/seed
go build -o "$RESULTS_DIR/sse" ./loadtest/sse

podman build -q -t "localhost/$run_id-server" --build-arg VERSION=loadtest -f deploy/Containerfile.server . >/dev/null

# One pod like the real one: Postgres and the server share localhost. Both ports are published
# on random free localhost ports, 5432 of the host stays alone.
podman pod create --name "$run_id" --network pasta -p 127.0.0.1::5432 -p 127.0.0.1::8000 >/dev/null
podman run -d --pod "$run_id" --name "$run_id-postgres" --cpus "$POSTGRES_CPUS" --memory "$POSTGRES_MEMORY" \
  --tmpfs /var/lib/postgresql/data -e POSTGRES_PASSWORD=load "$POSTGRES_IMAGE" \
  -c shared_preload_libraries=pg_stat_statements -c pg_stat_statements.track=all >/dev/null
for _ in $(seq 120); do
  podman exec "$run_id-postgres" pg_isready -q -h 127.0.0.1 -U postgres && break
  sleep 0.5
done
podman exec "$run_id-postgres" pg_isready -q -h 127.0.0.1 -U postgres || { echo "loadtest: Postgres not ready" >&2; exit 1; }
pg_port=$(podman port "$run_id-postgres" 5432/tcp | sed 's/.*://')
server_port=$(podman port "$run_id-postgres" 8000/tcp | sed 's/.*://')
database_url="postgres://postgres:load@127.0.0.1:5432/postgres?sslmode=disable"
host_database_url="postgres://postgres:load@127.0.0.1:$pg_port/postgres?sslmode=disable"
base_url="http://127.0.0.1:$server_port"
sql() { podman exec "$run_id-postgres" psql -q -At -U postgres -c "$1"; }

podman run --rm --pod "$run_id" -e DATABASE_URL="$database_url" "localhost/$run_id-server" migrate >/dev/null
sql "CREATE EXTENSION pg_stat_statements" >/dev/null
echo "loadtest: seeding"
"$RESULTS_DIR/seed" -db "$host_database_url" -out "$RESULTS_DIR" | tee "$RESULTS_DIR/seed.log" | tail -n 1

metrics_token=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
podman run -d --pod "$run_id" --name "$run_id-server" --cpus "$SERVER_CPUS" --memory "$SERVER_MEMORY" \
  -e DATABASE_URL="$database_url" -e LISTEN_ADDR=:8000 -e METRICS_TOKEN="$metrics_token" \
  "localhost/$run_id-server" serve >/dev/null
for _ in $(seq 120); do
  curl -sf --max-time 2 "$base_url/api/healthz" >/dev/null && break
  sleep 0.5
done
curl -sf --max-time 2 "$base_url/api/healthz" >/dev/null || { podman logs "$run_id-server" | tail -n 20 >&2; echo "loadtest: server not up" >&2; exit 1; }

# The numbers are worthless when something else keeps the host busy.
waited=0
while [ "$(awk -v max="$LOAD_AVERAGE_MAX" '{ print ($1 > max) }' /proc/loadavg)" = 1 ]; do
  [ "$waited" -lt 1800 ] || { echo "loadtest: host load stays above $LOAD_AVERAGE_MAX, giving up" >&2; exit 1; }
  echo "loadtest: load average $(cut -d' ' -f1 /proc/loadavg) is above $LOAD_AVERAGE_MAX, waiting"
  sleep 30
  waited=$((waited + 30))
done
echo "loadtest: load average before the run: $(cut -d' ' -f1-3 /proc/loadavg)" | tee "$RESULTS_DIR/host.txt"
{
  echo "cores: $(nproc)"
  grep -E 'MemTotal|MemAvailable' /proc/meminfo
  echo "server: $SERVER_CPUS cpus, $SERVER_MEMORY; postgres: $POSTGRES_CPUS cpus, $POSTGRES_MEMORY"
  podman exec "$run_id-postgres" postgres --version
  podman --version
} >>"$RESULTS_DIR/host.txt"
echo "$LOAD_STAGES" >"$RESULTS_DIR/stages.txt"
sql "CHECKPOINT" >/dev/null
sql "SELECT pg_stat_statements_reset()" >/dev/null

echo "loadtest: running ($LOAD_STAGES)"
node loadtest/sample.mjs "$run_id" "$base_url" "$metrics_token" "$RESULTS_DIR/samples.csv" &
pids+=("$!")
"$RESULTS_DIR/sse" -base "$base_url" -users "$RESULTS_DIR/users.json" -stages "$LOAD_STAGES" -out "$RESULTS_DIR" >"$RESULTS_DIR/sse.log" 2>&1 &
pids+=("$!")
# The k6 container joins the pod and talks to the server over the pod's localhost, so that its
# traffic does not cross the pasta port proxy (run 1 did, see docs/load-test.md). User 0 is the
# invoking user in rootless podman, so that it can read users.json and write the results. It is
# CPU-capped so that it does not starve the server, which has its own limit.
timeout 20m podman run --rm --name "$run_id-k6" --pod "$run_id" --cpus 6 --memory 3g --user 0:0 \
  -v "$PWD/loadtest/k6:/scripts:ro" -v "$RESULTS_DIR:/results" \
  -e BASE_URL="http://127.0.0.1:8000" -e USERS_FILE=/results/users.json -e STAGES="$LOAD_STAGES" -e RESULT_DIR=/results \
  "$K6_IMAGE" run --quiet --no-usage-report /scripts/scenario.js >"$RESULTS_DIR/k6.log" 2>&1 || echo "loadtest: k6 exited with $?" >&2
sleep 6 # the SSE client ends five seconds after the ramp

echo "loadtest: collecting"
curl -s -H "Authorization: Bearer $metrics_token" "$base_url/metrics" >"$RESULTS_DIR/metrics-final.txt" || true
sql "COPY (SELECT round(total_exec_time::numeric) AS total_ms, calls, round(mean_exec_time::numeric, 2) AS mean_ms, round(max_exec_time::numeric) AS max_ms, rows, regexp_replace(query, '\s+', ' ', 'g') AS query FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = 'postgres') ORDER BY total_exec_time DESC LIMIT 40) TO STDOUT WITH CSV HEADER" >"$RESULTS_DIR/pg-by-total-time.csv"
sql "COPY (SELECT round(mean_exec_time::numeric, 2) AS mean_ms, calls, round(max_exec_time::numeric) AS max_ms, round(total_exec_time::numeric) AS total_ms, rows, regexp_replace(query, '\s+', ' ', 'g') AS query FROM pg_stat_statements WHERE calls >= 50 AND dbid = (SELECT oid FROM pg_database WHERE datname = 'postgres') ORDER BY mean_exec_time DESC LIMIT 40) TO STDOUT WITH CSV HEADER" >"$RESULTS_DIR/pg-by-mean-time.csv"
podman logs "$run_id-server" 2>&1 | gzip >"$RESULTS_DIR/server.log.gz"
podman logs "$run_id-server" 2>&1 | grep -c -i '"level":"error"\|panic' >"$RESULTS_DIR/server-error-lines.txt" || true
podman logs "$run_id-server" 2>&1 | grep -i '"level":"error"\|panic' | head -n 50 >"$RESULTS_DIR/server-errors.log" || true
node loadtest/report.mjs "$RESULTS_DIR" >"$RESULTS_DIR/report.md"
echo "loadtest: done, report in $RESULTS_DIR/report.md"
