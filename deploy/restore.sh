#!/usr/bin/env bash
# Restores a backup made by backup.sh into a running Lanes podman pod: the database and the file
# store together. `make restore BACKUP=<dir>` runs it.
#
#   deploy/restore.sh [--force] <backup directory>
#
# Nothing is touched before the backup has been verified (checksums, the dump and the file
# archive are read through once). The restore refuses to overwrite data: it stops when the
# database holds users or the file store holds files, unless --force says that they may be
# replaced. The server container is stopped during the restore and started again at the end.
# The Postgres container must be running; the database is dropped and created anew, so the
# restore also works into a database the server has already migrated (and left empty).
#
# Settings: the same environment variables as backup.sh, plus
#   SERVER_CONTAINER  the server container (default <pod>-server); optional, it is only stopped
#                     and started when it is running
set -euo pipefail

pod=${LANES_POD:-lanes}
pg=${PG_CONTAINER:-$pod-postgres}
server=${SERVER_CONTAINER:-$pod-server}
db_user=${POSTGRES_USER:-lanes}
db_name=${POSTGRES_DB:-lanes}
files_dir=${FILES_DIR:-$HOME/.local/share/lanes/files}

force=
if [ "${1:-}" = --force ]; then force=1; shift; fi
[ $# -eq 1 ] || { echo "usage: $0 [--force] <backup directory>" >&2; exit 2; }
backup=${1%/}

die() { echo "restore: $*" >&2; exit 1; }
psql_value() { podman exec "$pg" psql -U "$db_user" -d "${2:-$db_name}" -tAc "$1"; }

echo "verifying $backup"
for part in db.dump files.tar manifest.txt SHA256SUMS; do
  [ -f "$backup/$part" ] || die "$backup is not a backup: $part is missing"
done
(cd "$backup" && sha256sum --check --quiet SHA256SUMS) || die "checksums do not match, the backup is damaged"
[ "$(podman inspect -f '{{.State.Running}}' "$pg" 2>/dev/null)" = true ] || die "container $pg is not running"
podman exec -i "$pg" pg_restore --list < "$backup/db.dump" > /dev/null || die "db.dump cannot be read by $pg (a newer Postgres made it?)"
tar -tf "$backup/files.tar" > /dev/null || die "files.tar cannot be read"
cat "$backup/manifest.txt"

mkdir -p "$files_dir"
users=$(psql_value "SELECT CASE WHEN to_regclass('public.users') IS NULL THEN 0 ELSE (SELECT count(*) FROM public.users) END")
stored_files=$(podman unshare find "$files_dir" -type f | wc -l)
if [ "$users" != 0 ] || [ "$stored_files" != 0 ]; then
  [ -n "$force" ] || die "the target is not empty ($users users, $stored_files files in $files_dir); nothing was changed. Use --force (make restore FORCE=1) to replace it"
  echo "replacing $users users and $stored_files files (--force)"
fi

server_was_running=
if [ "$(podman inspect -f '{{.State.Running}}' "$server" 2>/dev/null || true)" = true ]; then
  server_was_running=1
  echo "stopping $server"
  podman stop "$server" > /dev/null
fi

echo "restoring the database $db_name"
psql_value "DROP DATABASE IF EXISTS $db_name WITH (FORCE)" postgres > /dev/null
psql_value "CREATE DATABASE $db_name OWNER $db_user" postgres > /dev/null
podman exec -i "$pg" pg_restore -U "$db_user" -d "$db_name" --no-owner --exit-on-error < "$backup/db.dump"

echo "restoring the file store $files_dir"
podman unshare find "$files_dir" -mindepth 1 -delete
podman unshare tar -C "$files_dir" -xpf "$backup/files.tar"

if [ -n "$server_was_running" ]; then
  echo "starting $server"
  podman start "$server" > /dev/null
fi
echo "restored $backup"
