#!/usr/bin/env bash
# Backs up a Lanes podman pod (deploy/pod.yaml): a pg_dump of the database and a tar of the file
# store, in one dated directory under BACKUP_DIR. `make backup` runs it; restore.sh reads it.
#
#   deploy/backup.sh [--if-present]
#
# --if-present: do nothing, successfully, when the pod's database is not running or holds no
# schema yet (a first start); `make up` uses it for the backup before an upgrade.
#
# Settings, all from the environment:
#   LANES_POD         pod name (default lanes); its containers are <pod>-postgres and <pod>-server
#   PG_CONTAINER      the Postgres container (default <pod>-postgres)
#   POSTGRES_USER, POSTGRES_DB   database login and name (default lanes, as in pod.yaml)
#   FILES_DIR         host directory of the file store (default ~/.local/share/lanes/files)
#   BACKUP_DIR        where backups go (default ~/.local/share/lanes-backups)
#
# The dump is taken first and the files after it, so every file a row of the dump refers to is in
# the backup unless someone deleted it in between. Stop the server first
# (podman stop <pod>-server) for a backup that is exactly consistent.
set -euo pipefail

pod=${LANES_POD:-lanes}
pg=${PG_CONTAINER:-$pod-postgres}
db_user=${POSTGRES_USER:-lanes}
db_name=${POSTGRES_DB:-lanes}
files_dir=${FILES_DIR:-$HOME/.local/share/lanes/files}
backup_dir=${BACKUP_DIR:-$HOME/.local/share/lanes-backups}
if_present=
case "${1:-}" in
  "") ;;
  --if-present) if_present=1 ;;
  *) echo "usage: $0 [--if-present]" >&2; exit 2 ;;
esac

psql_value() { podman exec "$pg" psql -U "$db_user" -d "$db_name" -tAc "$1"; }

if [ -n "$if_present" ]; then
  if ! podman container exists "$pg" || [ "$(podman inspect -f '{{.State.Running}}' "$pg")" != true ]; then
    echo "backup skipped: container $pg is not running (no existing database to protect)" >&2
    exit 0
  fi
  if [ -z "$(psql_value "SELECT to_regclass('public.goose_db_version')")" ]; then
    echo "backup skipped: the database has no schema yet" >&2
    exit 0
  fi
fi
[ -d "$files_dir" ] || { echo "file store $files_dir does not exist (set FILES_DIR)" >&2; exit 1; }

dest="$backup_dir/lanes-$(date +%Y%m%d-%H%M%S)"
[ ! -e "$dest" ] || { echo "$dest exists already; try again in a second" >&2; exit 1; }
work="$dest.partial"
rm -rf "$work"
mkdir -p "$work"
trap 'rm -rf "$work"' EXIT

echo "dumping database $db_name from $pg"
podman exec "$pg" pg_dump -U "$db_user" -d "$db_name" --format=custom > "$work/db.dump"

# podman unshare: the files belong to a sub-uid of the host user (the image runs as 65532), which
# only the user namespace can read and which tar then records numerically.
echo "archiving the file store $files_dir"
podman unshare tar -C "$files_dir" -cf "$work/files.tar" .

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
trap - EXIT
echo "backup written to $dest"
