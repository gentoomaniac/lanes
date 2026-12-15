# Development

```
make check   # gofumpt, go vet, tests against a throwaway Postgres, frontend type check and build
make fmt     # format the Go code with gofumpt (the version CI uses)
make e2e     # browser smoke test with screenshots (needs Chrome)
make build   # bin/lanes
```

The frontend lives in `web/`; `npm run dev` serves it with an `/api` proxy to `LANES_API`
(default `http://127.0.0.1:8000`). `make e2e` runs a puppeteer smoke test (`web/e2e/`) against
a throwaway Postgres, `bin/lanes` and the built frontend and saves screenshots; it needs Chrome
and is not part of `make check`.
To run the server by hand:

```
DATABASE_URL=postgres://user:pass@localhost:5433/lanes bin/lanes -vv serve
```

`lanes migrate` only applies the database migrations. Project rules for contributors and agents
are in [AGENTS.md](../AGENTS.md).

CI runs the same checks on every push (with `go test -race`); see [ci.md](ci.md). The
gofumpt version is pinned in the Makefile and `tests.yaml`; change both together.

The README badges for Go and the license are static: update the Go badge when `go.mod` moves to
a new Go version. The tests, release and version badges come from GitHub and shields.io; the
shields.io release badge only works once the repository is public.
