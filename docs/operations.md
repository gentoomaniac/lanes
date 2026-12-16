# Operations

Running, upgrading and backing up an instance. Settings are in [configuration.md](configuration.md).

## Upgrading

### compose

`docker-compose.yml` pins both images to one release with `LANES_VERSION` (the default in the
file is the release you checked out). To upgrade, change that one value, in the shell or in the
`.env` file next to the compose file, and recreate the containers:

```sh
echo LANES_VERSION=0.3.0 >> .env     # or edit the existing line
docker compose pull
docker compose up -d
```

The server and the web container must run the same release, which is why one variable sets both.
The server applies the database migrations when it starts.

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
does not migrate the database. The list holds files in the store that no attachment, board
photo, avatar, link preview or staged import file refers to (including leftover uploads in
`tmp/`), and database rows that refer to a file that is not in the store. Rows are only
reported, never changed; a missing file usually means the file store and the database come
from different backups.

In the pod or in compose, run the command in a one-off server container on the same network and
volumes; for compose:

```sh
docker compose stop server
docker compose run --rm server files        # add --delete to remove
docker compose start server
```
