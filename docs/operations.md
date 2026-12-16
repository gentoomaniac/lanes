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
