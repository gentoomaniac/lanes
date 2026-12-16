#!/usr/bin/env bash
# Backs up a Lanes podman pod (deploy/pod.yaml): a pg_dump of the database and a tar of the file
# store, in one dated directory under BACKUP_DIR. `make backup` runs it; restore.sh reads it.
#
#   deploy/backup.sh [--if-present]
#
# --if-present: do nothing, successfully, when there is no database yet or it holds no schema (a
# first start); `make up` uses it for the backup before an upgrade. When the pod is down but its
# Postgres volume exists, a temporary Postgres container is started on the volume for the dump.
#
# Settings, all from the environment:
#   LANES_POD         pod name (default lanes); its containers are <pod>-postgres and <pod>-server
#   PG_CONTAINER      the Postgres container (default <pod>-postgres)
#   POSTGRES_USER, POSTGRES_DB   database login and name (default lanes, as in pod.yaml)
#   PG_VOLUME, POSTGRES_IMAGE   the Postgres data volume (default lanes-pgdata) and image
#                     (default docker.io/library/postgres:17), used with --if-present when the pod is down
#   FILES_DIR         host directory of the file store (default ~/.local/share/lanes/files)
#   BACKUP_DIR        where backups go (default ~/.local/share/lanes-backups)
#
# The dump is taken first and the files after it, so every file a row of the dump refers to is in
# the backup unless someone deleted it in between. Stop the server first
# (podman stop <pod>-server) for a backup that is exactly consistent.
set -euo pipefail
# The dump holds password hashes and sessions.
umask 077

pod=${LANES_POD:-lanes}
pg=${PG_CONTAINER:-$pod-postgres}
db_user=${POSTGRES_USER:-lanes}
db_name=${POSTGRES_DB:-lanes}
files_dir=${FILES_DIR:-$HOME/.local/share/lanes/files}
pg_volume=${PG_VOLUME:-lanes-pgdata}
pg_image=${POSTGRES_IMAGE:-docker.io/library/postgres:17}
backup_dir=${BACKUP_DIR:-$HOME/.local/share/lanes-backups}
if_present=
case "${1:-}" in
  "") ;;
  --if-present) if_present=1 ;;
  *) echo "usage: $0 [--if-present]" >&2; exit 2 ;;
esac

psql_value() { podman exec "$pg" psql -U "$db_user" -d "$db_name" -tAc "$1"; }

temp_pg=
cleanup() {
  [ -z "$temp_pg" ] || podman rm -f "$temp_pg" > /dev/null 2>&1 || true
  [ -z "${work:-}" ] || rm -rf "$work"
}
trap cleanup EXIT
pg_running() { [ "$(podman inspect -f '{{.State.Running}}' "$pg" 2>/dev/null)" = true ]; }

if [ -n "$if_present" ] && ! pg_running; then
  if ! podman volume exists "$pg_volume"; then
    echo "backup skipped: no database to protect (no running $pg, no volume $pg_volume)" >&2
    exit 0
  fi
  echo "the pod is down; starting a temporary Postgres on the volume $pg_volume for the backup"
  temp_pg=lanes-backup-postgres-$$
  podman run -d --name "$temp_pg" -v "$pg_volume:/var/lib/postgresql/data" "$pg_image" > /dev/null
  pg=$temp_pg
  for _ in $(seq 120); do
    podman exec "$pg" pg_isready -q -h 127.0.0.1 -U "$db_user" && break
    sleep 0.5
  done
fi
if [ -n "$if_present" ] && [ -z "$(psql_value "SELECT to_regclass('public.goose_db_version')")" ]; then
  echo "backup skipped: the database has no schema yet" >&2
  exit 0
fi
[ -d "$files_dir" ] || { echo "file store $files_dir does not exist (set FILES_DIR)" >&2; exit 1; }

dest="$backup_dir/lanes-$(date +%Y%m%d-%H%M%S)"
[ ! -e "$dest" ] || { echo "$dest exists already; try again in a second" >&2; exit 1; }
work="$dest.partial"
rm -rf "$work"
mkdir -p "$work"

echo "dumping database $db_name from $pg"
podman exec "$pg" pg_dump -U "$db_user" -d "$db_name" --format=custom > "$work/db.dump"

# podman unshare: the files belong to a sub-uid of the host user (the image runs as 65532), which
# only the user namespace can read and which tar then records numerically.
echo "archiving the file store $files_dir"
# tmp/ holds uploads in progress, which are partial and change while tar reads them; tar exits 1
# when a file changed during the read, which is no failure here.
tar_status=0
podman unshare tar -C "$files_dir" --exclude=./tmp -cf "$work/files.tar" . || tar_status=$?
[ "$tar_status" -le 1 ] || { echo "archiving the file store failed (tar exit $tar_status)" >&2; exit 1; }
[ "$tar_status" = 0 ] || echo "warning: a file changed while it was archived (an upload in progress?)" >&2

# Prove that both parts can be read back before the backup counts as one.
podman exec -i "$pg" pg_restore --list < "$work/db.dump" > /dev/null
tar -tf "$work/files.tar" > /dev/null

{
  echo "created: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "database: $db_name"
  echo "postgres: $(podman exec "$pg" pg_dump --version)"
  echo "migration: $(psql_value "SELECT max(version_id) FROM goose_db_version" || true)"
  echo "files: $(tar -tf "$work/files.tar" | grep -vc '/$' || true)"
} > "$work/manifest.txt"
(cd "$work" && sha256sum db.dump files.tar manifest.txt > SHA256SUMS)

mv "$work" "$dest"
work=
echo "backup written to $dest"
