#!/usr/bin/env bash
# Tests backup.sh and restore.sh on throwaway pods (postgres and server containers, nothing of the
# real `lanes` pod or its volume is used): puts data and a file into pod A, backs it up, restores
# it into the fresh pod B and checks that both came back; also that a restore into a non-empty
# instance, a damaged backup and a missing pod are handled. `make backup-test` runs it.
# Needs podman and jq; builds the server image from this checkout under a throwaway tag.
set -euo pipefail
cd "$(dirname "$0")/.."

command -v jq > /dev/null || { echo "backup-test needs jq" >&2; exit 1; }
id=$$-$(date +%s)
pod_a=lanes-bt-a-$id
pod_b=lanes-bt-b-$id
pod_vol=lanes-bt-vol-$id
image=localhost/lanes-server:bt-$id
scratch=$HOME/.cache/trello-work/backup-restore/test-$id
export BACKUP_DIR=$scratch/backups
postgres_image=${POSTGRES_IMAGE:-docker.io/library/postgres:17}

cleanup() {
  podman pod rm -f "$pod_a" "$pod_b" > /dev/null 2>&1 || true
  podman rm -f "$pod_vol-init" > /dev/null 2>&1 || true
  podman rm -f "$pod_vol-busy" > /dev/null 2>&1 || true
  podman volume rm -f "$pod_vol-empty" > /dev/null 2>&1 || true
  podman volume rm -f "$pod_vol" > /dev/null 2>&1 || true
  podman rmi -f "$image" > /dev/null 2>&1 || true
  # The files belong to a sub-uid; only the user namespace may delete them.
  podman unshare rm -rf "$scratch" 2> /dev/null || true
}
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
check() { echo "ok: $*"; }

mkdir -p "$scratch"
podman build -q -t "$image" -f deploy/Containerfile.server . > /dev/null

# start_pod NAME: Postgres and the server in one pod that publishes the server on a random
# localhost port, like deploy/pod.yaml's pod (without nginx). Prints nothing; sets nothing.
start_pod() {
  local name=$1 files=$scratch/files-$1
  mkdir -p "$files"
  podman unshare chown 65532:65532 "$files"
  podman pod create --name "$name" --network pasta -p 127.0.0.1::8000 > /dev/null
  podman run -d --pod "$name" --name "$name-postgres" --tmpfs /var/lib/postgresql/data \
    -e POSTGRES_USER=lanes -e POSTGRES_PASSWORD=lanes -e POSTGRES_DB=lanes "$postgres_image" > /dev/null
  for _ in $(seq 120); do
    podman exec "$name-postgres" pg_isready -q -h 127.0.0.1 -U lanes && break
    sleep 0.5
  done
  podman run -d --pod "$name" --name "$name-server" -v "$files:/var/lib/lanes/files" \
    -e DATABASE_URL='postgres://lanes:lanes@127.0.0.1:5432/lanes?sslmode=disable' \
    -e LISTEN_ADDR=:8000 -e ATTACHMENTS_DIR=/var/lib/lanes/files "$image" serve > /dev/null
  wait_healthy "$name"
}

url_of() { echo "http://127.0.0.1:$(podman port "$1-server" 8000/tcp | sed 's/.*://')"; }

wait_healthy() {
  for _ in $(seq 60); do
    curl -sf "$(url_of "$1")/api/healthz" > /dev/null && return
    sleep 0.5
  done
  fail "$1 did not become healthy"
}

# api POD METHOD PATH [CURL ARGS...]: one request with the cookie jar of the pod's test user.
api() {
  local pod=$1 method=$2 path=$3
  shift 3
  curl -sf -X "$method" -b "$scratch/jar-$pod" -c "$scratch/jar-$pod" -H 'X-Requested-With: lanes' "$@" "$(url_of "$pod")$path"
}
json() { api "$1" "$2" "$3" -H 'Content-Type: application/json' -d "$4"; }

echo "starting pods (the server image is built first)"
start_pod "$pod_a"
start_pod "$pod_b"

json "$pod_a" POST /api/auth/register '{"email":"ada@example.com","name":"Ada","password":"correct horse battery"}' > /dev/null
board=$(json "$pod_a" POST /api/boards '{"title":"Backup test board"}' | jq -r .id)
list=$(json "$pod_a" POST "/api/boards/$board/lists" '{"title":"To do"}' | jq -r .id)
card=$(json "$pod_a" POST "/api/lists/$list/cards" '{"title":"Backup test card"}' | jq -r .id)
head -c 300000 /dev/urandom > "$scratch/upload.bin"
attachment=$(api "$pod_a" POST "/api/cards/$card/attachments" -F "file=@$scratch/upload.bin;filename=upload.bin" | jq -r .id)
check "data created in $pod_a (board, card, a 300 kB attachment)"

export FILES_DIR=$scratch/files-$pod_a
LANES_POD=$pod_a deploy/backup.sh
backup=$(ls -d "$BACKUP_DIR"/lanes-*)
[ -f "$backup/db.dump" ] && [ -f "$backup/files.tar" ] && [ -f "$backup/SHA256SUMS" ] || fail "backup lacks parts: $(ls "$backup")"
check "backup written to $backup"

# A restore must not overwrite an instance that holds data.
if LANES_POD=$pod_a deploy/restore.sh "$backup" > "$scratch/refused.log" 2>&1; then fail "restore into a non-empty instance was not refused"; fi
grep -q "not empty" "$scratch/refused.log" || fail "refusal does not say why: $(cat "$scratch/refused.log")"
[ "$(podman inspect -f '{{.State.Running}}' "$pod_a-server")" = true ] || fail "a refused restore stopped the server"
check "restore into the non-empty $pod_a refused, server untouched"

# A damaged backup is caught before anything is changed.
cp -r "$backup" "$scratch/damaged"
echo garbage >> "$scratch/damaged/files.tar"
export FILES_DIR=$scratch/files-$pod_b
if LANES_POD=$pod_b deploy/restore.sh "$scratch/damaged" > "$scratch/damaged.log" 2>&1; then fail "damaged backup was accepted"; fi
grep -q "damaged" "$scratch/damaged.log" || fail "damaged backup: wrong message: $(cat "$scratch/damaged.log")"
[ "$(podman inspect -f '{{.State.Running}}' "$pod_b-server")" = true ] || fail "a damaged backup stopped the server"
check "damaged backup refused before any change"

# A server started with --tls-self-signed has made its certificate by now; that is not data.
podman unshare sh -c 'mkdir -p "$1/tls" && echo cert > "$1/tls/self-signed.crt"' sh "$scratch/files-$pod_b"

# The real restore into the fresh pod B, whose server has already migrated an empty database
# and holds a certificate: the restore counts neither as data, so it needs no --force.
LANES_POD=$pod_b deploy/restore.sh "$backup"
wait_healthy "$pod_b"
cp "$scratch/jar-$pod_a" "$scratch/jar-$pod_b" # the sessions are in the database, so A's cookie works in B
[ "$(api "$pod_b" GET /api/boards | jq -r --arg b "$board" '.personal[] | select(.id == $b) | .title')" = "Backup test board" ] || fail "the board did not come back"
api "$pod_b" GET "/api/attachments/$attachment" | cmp - "$scratch/upload.bin" || fail "the attachment differs"
check "database and attachment restored into $pod_b"

# Restoring over the restored instance needs --force, and then works again.
if LANES_POD=$pod_b deploy/restore.sh "$backup" > /dev/null 2>&1; then fail "second restore without --force succeeded"; fi
LANES_POD=$pod_b deploy/restore.sh --force "$backup" > /dev/null
wait_healthy "$pod_b"
api "$pod_b" GET "/api/attachments/$attachment" | cmp - "$scratch/upload.bin" || fail "the attachment differs after --force"
check "--force replaces a non-empty instance"

# A restore whose dump does not load must leave the instance as it was. Postgres templates make
# the load fail: a "users" table in template1 exists in every new database.
psql_b() { podman exec "$pod_b-postgres" psql -U lanes -d "$1" -tAc "$2"; }
psql_b template1 'CREATE TABLE users()' > /dev/null
if LANES_POD=$pod_b deploy/restore.sh --force "$backup" > "$scratch/failed-load.log" 2>&1; then fail "a dump that cannot load was restored"; fi
psql_b template1 'DROP TABLE users' > /dev/null
grep -q "nothing was changed" "$scratch/failed-load.log" || fail "failed load: wrong message: $(cat "$scratch/failed-load.log")"
[ "$(podman inspect -f '{{.State.Running}}' "$pod_b-server")" = true ] || fail "a failed load stopped the server"
[ "$(psql_b postgres "SELECT count(*) FROM pg_database WHERE datname = 'lanes_restore'")" = 0 ] || fail "the temporary database was left behind"
[ "$(api "$pod_b" GET /api/boards | jq -r '.personal | length')" = 1 ] || fail "a failed load changed the database"
api "$pod_b" GET "/api/attachments/$attachment" | cmp - "$scratch/upload.bin" || fail "a failed load changed the files"
check "a dump that does not load leaves the instance untouched"

# lanes files (docs/operations.md) in a one-off container of the pod, with the server stopped.
orphan=$scratch/files-$pod_b/ab/abcdefabcdefabcdefabcdefabcdefab
podman unshare sh -c "mkdir -p '$(dirname "$orphan")' && echo stray > '$orphan' && chown -R 65532:65532 '$(dirname "$orphan")'"
podman stop "$pod_b-server" > /dev/null
lanes_files() {
  podman run --rm --pod "$pod_b" -v "$scratch/files-$pod_b:/var/lib/lanes/files" \
    -e DATABASE_URL='postgres://lanes:lanes@127.0.0.1:5432/lanes?sslmode=disable' "$image" files "$@"
}
lanes_files | grep -q "1 orphan files" || fail "lanes files did not find the orphan"
lanes_files --delete | grep -q "deleted orphan files" || fail "lanes files --delete failed"
lanes_files | grep -q "^0 orphan files (0 bytes), 0 rows refer to a missing file" || fail "lanes files still finds problems"
podman start "$pod_b-server" > /dev/null
check "lanes files finds and deletes an orphan, and the restored store has none"

# make up's backup before an upgrade: taken when the database exists, skipped when it does not.
sleep 1 # backup directories are named by the second
FILES_DIR=$scratch/files-$pod_b LANES_POD=$pod_b deploy/backup.sh --if-present > /dev/null
[ "$(ls "$BACKUP_DIR" | wc -l)" = 2 ] || fail "--if-present took no backup of an existing database"
LANES_POD=lanes-bt-missing-$id PG_VOLUME=lanes-bt-no-volume-$id deploy/backup.sh --if-present 2> /dev/null || fail "--if-present failed with nothing to back up"
[ "$(ls "$BACKUP_DIR" | wc -l)" = 2 ] || fail "--if-present backed up a database that does not exist"
# The pod is down but its volume has a database (after make down): a temporary Postgres dumps it.
podman run -d --name "$pod_vol-init" -v "$pod_vol:/var/lib/postgresql/data" \
  -e POSTGRES_USER=lanes -e POSTGRES_PASSWORD=lanes -e POSTGRES_DB=lanes "$postgres_image" > /dev/null
for _ in $(seq 120); do podman exec "$pod_vol-init" pg_isready -q -h 127.0.0.1 -U lanes && break; sleep 0.5; done
podman exec "$pod_vol-init" psql -U lanes -d lanes -qc 'CREATE TABLE goose_db_version (version_id bigint); INSERT INTO goose_db_version VALUES (7)'
podman rm -f "$pod_vol-init" > /dev/null
sleep 1
LANES_POD=lanes-bt-missing-$id PG_VOLUME=$pod_vol FILES_DIR=$scratch/files-$pod_b deploy/backup.sh --if-present > /dev/null
[ "$(ls "$BACKUP_DIR" | wc -l)" = 3 ] || fail "no backup of the database on the volume of a stopped pod"
grep -q "migration: 7" "$BACKUP_DIR"/lanes-*/manifest.txt || fail "the backup of the stopped pod's volume lacks its data"
check "--if-present backs up a running or stopped pod's database and skips when there is none"

# Guards of the temporary Postgres: never on a volume another container uses, never on an empty one.
podman run -d --name "$pod_vol-busy" -v "$pod_vol:/d" "$postgres_image" sleep 300 > /dev/null
if LANES_POD=lanes-bt-missing-$id PG_VOLUME=$pod_vol FILES_DIR=$scratch/files-$pod_b deploy/backup.sh --if-present > "$scratch/busy.log" 2>&1; then
  fail "a backup started a Postgres on a volume in use"
fi
grep -q "in use by" "$scratch/busy.log" || fail "busy volume: wrong message: $(cat "$scratch/busy.log")"
podman rm -f "$pod_vol-busy" > /dev/null
podman volume create "$pod_vol-empty" > /dev/null
LANES_POD=lanes-bt-missing-$id PG_VOLUME=$pod_vol-empty FILES_DIR=$scratch/files-$pod_b deploy/backup.sh --if-present > "$scratch/empty.log" 2>&1 ||
  fail "an empty volume made the backup fail: $(cat "$scratch/empty.log")"
grep -q "no PG_VERSION" "$scratch/empty.log" || fail "empty volume: wrong message: $(cat "$scratch/empty.log")"
[ "$(ls "$BACKUP_DIR" | wc -l)" = 3 ] || fail "a backup was taken of an empty volume"
[ -z "$(podman ps -a --format '{{.Names}}' --filter name=lanes-backup-postgres-)" ] || fail "a temporary Postgres was left behind"
check "the temporary Postgres refuses a volume in use and skips an empty one"

echo "backup-test passed"
