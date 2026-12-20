# Operations

Running, upgrading and backing up an instance. Settings are in [configuration.md](configuration.md).

A Lanes instance keeps its data in two places that belong together: the PostgreSQL database
and the file store (`ATTACHMENTS_DIR`: attachments, board photos, avatars, link preview
pictures). The database refers to files by key, so a backup has to hold both from about the same
time, and a restore has to put both back.

## Backup and restore (podman pod)

```sh
make backup                                  # one dated directory under ~/.local/share/lanes-backups
make restore BACKUP=~/.local/share/lanes-backups/lanes-20261216-064402
make restore BACKUP=... FORCE=1              # replace data that is already there
```

A backup is a directory `lanes-YYYYMMDD-HHMMSS` with

- `db.dump`: `pg_dump --format=custom`, run inside the Postgres container so that the client
  matches the server version,
- `files.tar`: the file store (read through `podman unshare`, because the files belong to the
  sub-uid of the image's user 65532),
- `manifest.txt` (date, Postgres version, migration version, file count) and `SHA256SUMS`.

If `--tls-self-signed` is on, the file store also holds `tls/` with the server's private key, so
a backup contains it. The scripts create the backup directory with mode 0700 (`umask 077`); keep
it that way when you copy backups elsewhere. `lanes files` never reports or deletes `tls/`.

The scripts are `deploy/backup.sh` and `deploy/restore.sh`; `make` only passes the file store
path. They read these environment variables:

| Variable | Default | Meaning |
|----------|---------|---------|
| `LANES_POD` | `lanes` | Pod name; its containers are `<pod>-postgres` and `<pod>-server` |
| `PG_VOLUME`, `POSTGRES_IMAGE` | `lanes-pgdata`, `docker.io/library/postgres:17` | Postgres data volume and image, for the backup of a stopped pod |
| `PG_CONTAINER`, `SERVER_CONTAINER` | `<pod>-postgres`, `<pod>-server` | Container names, when they differ |
| `POSTGRES_USER`, `POSTGRES_DB` | `lanes` | Database login and name (`deploy/pod.yaml`) |
| `FILES_DIR` | `~/.local/share/lanes/files` | Host directory of the file store |
| `BACKUP_DIR` | `~/.local/share/lanes-backups` | Where backups go |

The backup runs while the server does: the dump is taken first and the files after it, so every
file the dump refers to is in the backup unless someone deleted it in between (then `lanes
files` reports the row). For an exactly consistent backup run `podman stop lanes-server` first and
`podman start lanes-server` afterwards. Backups are never deleted by Lanes; remove old
directories yourself, and copy them off the machine: they sit next to the data they protect.

**Restore** verifies the backup before it changes anything: all parts present, checksums,
`pg_restore --list` on the dump and a read through the file archive. It refuses to run when the
Postgres container is not running, and when the target holds data (any user in the database or
any file in the file store) unless `FORCE=1` says it may be replaced. Then it unpacks the files
into `<FILES_DIR>.restoring` and loads the dump into a temporary database (`lanes_restore`); if
either fails, nothing of the instance has changed. Only then does it stop the server container,
drop the old database, rename the new one into place, replace the contents of the file store
(the directory itself stays, it is a bind mount) and start the server again. If something fails
after the server was stopped, the script says that the data may be half replaced, names the
backup and the unpacked files (both untouched) and leaves the server stopped. A database that the server has migrated
but that holds no users yet counts as empty, so a restore into a fresh installation needs no
`FORCE`:

```sh
SKIP_BACKUP=1 make up                        # fresh pod, empty database
make restore BACKUP=/path/to/lanes-20261216-064402
```

Restore into the same or a newer Lanes version than the one that made the backup; the server
migrates an older database when it starts, but an older server cannot read a newer schema. The
file store must come from the same backup as the database: files from another time show up as
orphans or missing files in `lanes files`.

`make backup-test` tests all of this: it starts two throwaway pods (it builds the server image
from the checkout under a temporary tag), backs one up and restores it into the other, and checks
that the database rows and an attachment came back, that restores into a non-empty instance and
from a damaged backup are refused, that a dump which does not load leaves the instance untouched, and that `lanes files` works. It touches nothing of the
`lanes` pod, needs podman and `jq`, takes about half a minute and is not part of `make check`.

## Backup and restore (compose)

The same two parts, by hand (the compose project name is the directory name; `docker volume ls`
shows the volume as `<project>_files`). Back up:

```sh
docker compose exec -T postgres pg_dump -U lanes -d lanes --format=custom > lanes-db.dump
docker run --rm -v <project>_files:/files:ro -v "$PWD:/backup" docker.io/library/alpine \
    tar -C /files -cf /backup/lanes-files.tar .
```

Restore into a running stack (the first line keeps people from writing while you restore):

```sh
docker compose exec -T postgres pg_restore --list < lanes-db.dump > /dev/null   # readable?
docker compose exec -T postgres psql -U lanes -d postgres \
    -c 'DROP DATABASE IF EXISTS lanes_restore' -c 'CREATE DATABASE lanes_restore OWNER lanes'
docker compose exec -T postgres pg_restore -U lanes -d lanes_restore --no-owner --exit-on-error < lanes-db.dump
docker run --rm -v <project>_files:/files -v "$PWD:/backup:ro" docker.io/library/alpine \
    sh -c 'tar -tf /backup/lanes-files.tar > /dev/null'                         # readable?
docker compose stop server web
docker compose exec -T postgres psql -U lanes -d postgres \
    -c 'DROP DATABASE lanes WITH (FORCE)' -c 'ALTER DATABASE lanes_restore RENAME TO lanes'
docker run --rm -v <project>_files:/files -v "$PWD:/backup:ro" docker.io/library/alpine \
    sh -c 'find /files -mindepth 1 -delete && tar -C /files -xpf /backup/lanes-files.tar'
docker compose start server web
```

Use your `POSTGRES_USER` and `POSTGRES_DB` when they are not `lanes`. The database is loaded into
`lanes_restore` first, so a dump that does not load leaves the running database alone.

## Upgrading

### podman pod

```sh
git pull        # or check out the release tag
make up
```

`make up` builds the images and, **before** the new server starts and migrates the database,
runs `deploy/backup.sh --if-present`: it backs up the running pod's database and file store, and
does nothing on a first start (no running Postgres container, or no schema yet). It stops the
upgrade when the backup fails. `SKIP_BACKUP=1 make up` leaves it out (a restart without a new
version, a full disk). When the pod was stopped with `make down`, its Postgres volume
(`PG_VOLUME`, default `lanes-pgdata`) may still hold the database: the backup then starts a
temporary Postgres container (same image as the pod's) on the volume for the dump and removes it
afterwards. It refuses, with an error, when any container that is not exited uses the volume
(two Postgres servers on one data directory corrupt it), and it skips a volume that holds no
database yet. With no running container and no volume it does nothing.

To go back, check out the old version, `make up` (with `SKIP_BACKUP=1`) and restore the backup the
upgrade made: `make restore BACKUP=... FORCE=1`. An older server cannot use a database that a
newer one migrated.

### compose

`docker-compose.yml` pins both images to one release with `LANES_VERSION` (the default in the
file is the latest release). To upgrade, take a backup (above), change that one value,
in the shell or in the `.env` file next to the compose file, and recreate the containers:

```sh
echo LANES_VERSION=0.12.0 >> .env     # or edit the existing line
docker compose pull
docker compose up -d
```

The server and the web container must run the same release, which is why one variable sets both.
The General tab of the server settings and the admin Overview show the version and commit of
both the server and the web app, and warn when they differ (a partial upgrade).
The server applies the database migrations when it starts.

## Two-step verification: a locked-out person, and the key

A person who lost their authenticator and their recovery codes asks an admin: in the Users tab,
"Turn off two-step" (a local admin with the password confirmed; the person is mailed, nothing else
of theirs is touched). They can turn it on again afterwards.

When the **only** admin is locked out, with no other local admin to do that, remove the factor in
the database (stop nothing; the next login of the person then asks for no code):

```sh
# podman pod; in compose use "docker compose exec -T postgres psql -U lanes -d lanes"
podman exec -i lanes-postgres psql -U lanes -d lanes -c \
  "DELETE FROM user_two_factor WHERE user_id = (SELECT id FROM users WHERE email = 'admin@example.com')"
```

A recovery-code row that is left behind is harmless: turning two-step on again replaces the set.

The secrets of the authenticators are sealed with the key `two_factor_key` in `server_settings`,
so a database backup holds both and a restore of the database restores both. A restore that
loses that row makes every second factor unreadable: the logins of those accounts fail until an
admin turns two-step off for each of them. Without a backup of the database there is no key to
recover (see [configuration.md](configuration.md)).

## Disk space

Uploads, avatars, link preview pictures and Trello imports leave `MIN_FREE_DISK_MB` (512 by
default) of the file store's filesystem free. When a file would take that space, the server
answers `507 Insufficient Storage` ("the server is low on disk space ...") and stores nothing;
reading and everything else keeps working. Free space or move the store, or lower the setting
(`0` turns the check off); see [configuration.md](configuration.md).

## Orphan files

Deleting a card or board normally deletes its files, but a crash between storing a file and
recording it, or an import that died, can leave files in the file store that no database row
refers to. `lanes files` finds them. Run it with the **server stopped**: a file that a running
upload has stored but not recorded yet looks like an orphan.

```sh
lanes files            # list orphan files and rows whose file is missing; changes nothing
lanes files --delete   # also remove the orphan files
```

It needs `DATABASE_URL` and `ATTACHMENTS_DIR` like the server (the same flags or variables) and
does not migrate the database. The list holds files in the store that no attachment, chat file, board
photo, avatar, link preview or staged import file refers to (including leftover uploads in
`tmp/`), and database rows that refer to a file that is not in the store. Rows are only
reported, never changed; a missing file usually means that the file store and the database come
from different backups.

In the pod the command runs in a one-off container next to the stopped server, with the same
file store:

```sh
podman stop lanes-server
podman run --rm --pod lanes -v ~/.local/share/lanes/files:/var/lib/lanes/files \
    -e DATABASE_URL='postgres://lanes:lanes@127.0.0.1:5432/lanes?sslmode=disable' \
    localhost/lanes-server:latest files          # add --delete to remove
podman start lanes-server
```

For compose:

```sh
docker compose stop server
docker compose run --rm server files             # add --delete to remove
docker compose start server
```
