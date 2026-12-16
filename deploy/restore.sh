#!/usr/bin/env bash
# Restores a backup made by backup.sh into a running Lanes podman pod: the database and the file
# store together. `make restore BACKUP=<dir>` runs it.
#
#   deploy/restore.sh [--force] <backup directory>
#
# Nothing is touched before the backup has been verified (checksums, the dump and the file
# archive are read through once). The restore refuses to overwrite data: it stops when the
# database holds users or the file store holds files, unless --force says that they may be
# replaced. The files are unpacked next to the file store and the dump is loaded into a temporary
# database first; only when both worked is the server container stopped, the old database
# dropped, the new one renamed into place and the file store replaced, and the server started
# again. A failure before that changes nothing. The Postgres container must be running; the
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
stored_files=$(podman unshare find "$files_dir" \( -path "$files_dir/tls" -o -path "$files_dir/tmp" \) -prune -o -type f -print | wc -l)
if [ "$users" != 0 ] || [ "$stored_files" != 0 ]; then
  [ -n "$force" ] || die "the target is not empty ($users users, $stored_files files in $files_dir); nothing was changed. Use --force (make restore FORCE=1) to replace it"
  echo "replacing $users users and $stored_files files (--force)"
fi

# Everything that can fail without harming the instance happens first: the files are unpacked
# next to the file store and the dump is loaded into a database of its own. Only then is the
# server stopped and both swapped in.
staging="$files_dir.restoring"
temp_db="${db_name}_restore"
cleanup_staging() {
  podman unshare rm -rf "$staging"
  psql_value "DROP DATABASE IF EXISTS $temp_db WITH (FORCE)" postgres > /dev/null 2>&1 || true
}
trap cleanup_staging EXIT

echo "unpacking the file store into $staging"
podman unshare rm -rf "$staging"
podman unshare mkdir "$staging"
podman unshare tar -C "$staging" -xpf "$backup/files.tar" || die "files.tar does not unpack; nothing was changed"

echo "loading the dump into the temporary database $temp_db"
psql_value "DROP DATABASE IF EXISTS $temp_db WITH (FORCE)" postgres > /dev/null
psql_value "CREATE DATABASE $temp_db OWNER $db_user" postgres > /dev/null
podman exec -i "$pg" pg_restore -U "$db_user" -d "$temp_db" --no-owner --exit-on-error < "$backup/db.dump" ||
  die "the dump does not load; nothing was changed"

server_was_running=
if [ "$(podman inspect -f '{{.State.Running}}' "$server" 2>/dev/null || true)" = true ]; then
  server_was_running=1
  echo "stopping $server"
  podman stop "$server" > /dev/null
fi
# From here on the instance is being replaced. A failure leaves it as the message says, with
# the server stopped; after a success the server runs again if it ran before.
swapping=1
on_exit() {
  status=$?
  if [ "$status" != 0 ] && [ -n "${swapping:-}" ]; then
    # The staged files may be all that is left of the new file store: keep them, and keep the
    # server stopped so that nothing runs on half replaced data.
    echo "restore FAILED while replacing the data: the database $db_name and the file store $files_dir may be half replaced." >&2
    echo "The server stays stopped. The backup $backup and the unpacked files in $staging are untouched." >&2
    echo "If the old database was already dropped, the loaded data may still be in the database $temp_db." >&2
    echo "Fix the error above and run the restore again (with --force)." >&2
    exit "$status"
  fi
  cleanup_staging
  if [ -n "$server_was_running" ]; then
    echo "starting $server" >&2
    podman start "$server" > /dev/null || true
  fi
}
trap on_exit EXIT

echo "replacing the database $db_name"
psql_value "DROP DATABASE $db_name WITH (FORCE)" postgres > /dev/null
psql_value "ALTER DATABASE $temp_db RENAME TO $db_name" postgres > /dev/null

echo "replacing the file store $files_dir"
podman unshare find "$files_dir" -mindepth 1 -delete
# Entries move one by one: the directory itself may be a bind mount and has to stay.
podman unshare find "$staging" -mindepth 1 -maxdepth 1 -exec mv -t "$files_dir" {} +

swapping=
echo "restored $backup"
