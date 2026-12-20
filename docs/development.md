# Development

```
make check   # gofumpt, go vet, tests against a throwaway Postgres, frontend lint, unit tests, type check and build
make fmt     # format the Go code with gofumpt (the version CI uses)
make e2e     # browser smoke test with screenshots (needs Chrome)
make readme-shots  # retake the README screenshots in docs/assets/screenshots from a seeded demo (needs Chrome)
make loadtest  # load test with up to 600 people against a seeded throwaway pod, about 12 minutes (docs/load-test.md)
make mail-preview  # write every email with sample data (HTML and text) to ~/.cache/trello-work/mails
make build   # bin/lanes
make backup  # back up the pod's database and file store together (restore: make restore BACKUP=<dir>; see operations.md)
make backup-test   # back up and restore between throwaway pods and check the data (needs podman and jq)
```

The frontend lives in `web/`; `npm run dev` serves it with an `/api` proxy to `LANES_API`
(default `http://127.0.0.1:8000`). `npm run lint` runs oxlint (`web/.oxlintrc.json`): the
correctness rules plus the React hooks rules, so a missing effect dependency fails `make check`.
Fix a finding in the code; where leaving a dependency out is intended, a one-line
`// oxlint-disable-next-line <rule> -- <reason>` is the exception. `make e2e` runs a puppeteer
smoke test (`web/e2e/`) against a throwaway Postgres, `bin/lanes` and the built frontend and
saves screenshots; it needs Chrome
and is not part of `make check`. The script builds its own server binary with `-tags e2e`
(under `~/.cache/trello-work/`) and starts it with `LANES_E2E_PREVIEW_ADDRESS=127.0.0.1:<port>`:
only that build can make link previews fetch, from exactly that local address (the test page
server), and a normal build has no such switch. The stack also has the generic OIDC, Google and GitHub login providers configured
(never contacted) so the login page shows its row of buttons. The ports are free ones from the kernel (podman picks the Postgres host port), so
`make e2e` can run in several worktrees at once; two runs from the same directory cannot, as
`vite preview` refuses to start a second time for one project there. The script waits (60 s) for
`/api/healthz` through the web server before the first page load and names what did not come
up if it fails.
The smoke test is a list of steps in `web/e2e/steps/` (one module per area: auth, cards, chat,
offline, admin, ...; the order they run in is `steps/index.mjs`) over a shared context
(`web/e2e/smoke.mjs`); the helpers the three scripts share are in `web/e2e/lib.mjs`. To debug one
part without the whole run, filter the steps: `E2E_STEPS=chat,reactions make e2e` runs the steps
whose id is, or else contains, one of the comma separated words. A step builds on what earlier ones left behind
(the user, the board, the page it stands on), and each step names those in its `needs`; the steps
a selected one needs run first and are marked "(needed by a selected step)" in the output.
`node web/e2e/smoke.mjs --list` prints the ids with their needs. A new step goes into
`steps/index.mjs` at the place where it runs, with the ids of the steps it relies on; the first
failing step ends the run, and its problems start with its id. Steps wait for what they expect
(`waitForText`, `waitForApi`, `waitUntil`, `settle` before a screenshot, see `lib.mjs`) and do not
sleep; the few `sleep`s left say in a comment why nothing can be waited for. A click on what the page
renders again right before (after a save, a viewport switch) goes through `clickWhenStable(selector)`,
which looks the element up when it clicks, not through a handle from `page.$`. Console errors a
step provokes on purpose are declared with its `expects` option or `expectErrorsDuring`.
CI runs a shorter script, `web/e2e/ci-smoke.mjs` (register, log in, board, list, card), in the `smoke` job
of `tests.yaml`; against any running Lanes: `BASE_URL=... CHROME=... node web/e2e/ci-smoke.mjs`.
`make readme-shots` reuses that stack (`web/e2e/run.sh` with `E2E_SCRIPT=readme-shots.mjs`): the
script seeds a demo team, board and cards through the API, generates every picture on a canvas
(no network) and overwrites the ten PNGs in `docs/assets/screenshots/`; retake them when the
board or card UI changes.
The emoji list for reactions (`pkg/emoji/emoji.json` and `web/src/emoji/emoji.json`, equal; a Go
test checks it) is generated from the Unicode file with
`node web/scripts/make-emoji.mjs <emoji-test.txt>`; run it when a new Emoji version should be
offered.
`make mail-preview` (`lanes mail-preview --dir DIR --url URL`) needs no database. To see the logo in
the HTML mails, nothing else is needed: the preview writes the logo as `mail-logo.png` next to the
pages (in a real mail it is an inline part). `--url` only sets the links; a `file:` URL would be
dropped from them by `html/template`.
It writes the summary email too (`daily-summary`, `weekly-summary` and `daily-summary-sparse`, with sample
data: all sections, the weekly wording, and only two sections). The schedule of the summary email is tested
through its real SQL statement with a fake clock (`pkg/api/daily_summary_schedule_test.go`), so those tests
need the throwaway Postgres of `make check`, like the other API tests.
To run the server by hand:

```
DATABASE_URL=postgres://user:pass@localhost:5433/lanes bin/lanes -vv serve
```

`lanes migrate` only applies the database migrations. Project rules for contributors and agents
are in [AGENTS.md](../AGENTS.md).

CI runs the same checks on every pull request (with `go test -race`); see [ci.md](ci.md). The
gofumpt version is pinned in the Makefile and `tests.yaml`; change both together.

The README badges for Go and the license are static: update the Go badge when `go.mod` moves to
a new Go version. The tests, release and version badges come from GitHub and shields.io; the
shields.io release badge only works once the repository is public.

## API

The JSON API is described in OpenAPI 3.1 at `/api/openapi.json` (served without a login; generated
from the routes and the Go request and response types, descriptions in
`pkg/api/openapi_operations.go`; a test fails when a route has no description). Create a personal API token on the Applications settings page ("API tokens"; the secret is shown
once) and send it as a bearer token. No CSRF header is needed with a token:

```
curl -H "Authorization: Bearer lanes_..." http://localhost:8080/api/boards
curl -H "Authorization: Bearer lanes_..." -H "Content-Type: application/json" \
     -d '{"title": "Ideas"}' http://localhost:8080/api/boards
```

A token acts as its user. It cannot manage tokens, change the profile or password, log out, list or
end login sessions (`/api/me/sessions`), download the personal data export (`/api/me/export`) or use the `/api/admin/` routes, and is limited to 600 requests per minute (429 with `Retry-After`).
A token created with the scope `read` can only make GET and HEAD requests; a write request gets
403.

**Bots.** An agent that should not act as a person gets a bot account ("Bots" on the Applications
settings page, or on the team's Settings page for a team's bots, which the team's owners and admins manage). A bot
cannot log in; it has API tokens, made per bot, and sees only the boards and teams it was added
to, like a person (add it from the member search; it shows a "bot of <owner>" badge). Disabling or
deleting a bot, or deactivating its owner, ends its tokens at once; what a deleted bot wrote
stays. Instance admins disable bots in the Users tab.
Agents use the same tokens through MCP: [mcp.md](mcp.md); the code is `pkg/mcp`.

**Personal data export.** `POST /api/me/export` (login session and sudo mode, see "Personal data
export" in [design.md](design.md)) streams one JSON file of what is stored about the person
(`pkg/api/personal_export*.go`). A new personal column or table has to be decided, or the tests
fail: add a `users` column to `exportedUserColumns` (and the struct and the mapping in
`personal_export_sections.go`) or to `exportLeftOutUserColumns` with its reason; a table that points
at `users` goes into `exportedUserRefs` or `exportLeftOutUserRefs`; a new audit kind needs an entry in
`exportAuditKinds` (what stays of its details) or in `exportAuditKindsLeftOut`. Adding a field
or a section keeps `version` 1; renaming, removing or changing the meaning of a field raises it
(`exportVersion`) and is listed in design.md. The golden file `pkg/api/testdata/personal_export.json`
pins the shape; `UPDATE_SNAPSHOTS=1 go test ./pkg/api -run TestPersonalExportHasThePlannedShape`
rewrites it, read its diff.

**Two-step verification.** `pkg/totp` (RFC 6238 on RFC 4226, standard library only) computes and
checks the codes and builds the `otpauth://` address; its tests run the RFC 6238 appendix B vectors
(SHA-1, cut to 6 digits), so a change of the algorithm shows there first. See "Two-step
verification" in [design.md](design.md). The second login step is `pkg/api/two_factor_login.go`;
the enrolment is `pkg/api/two_factor.go` and its routes (`/api/me/two-factor`, session only).
Tests turn it on through the routes with `enrol(t, client, clock)`, or with
`env.enableTwoFactor(t, userID)`, which writes the rows directly (the session of the client is then
one from before the enrolment, as after a real one on another device) and returns the secret and
the ten recovery codes, and compute codes with `totpAt(secret, time)` on a
`testClock` (`withClock`), so that a test chooses the 30 second step of a code. The e2e scripts
log in to such an account with `Client.login(email, password, {secret})` and
`submitLoginForm(page, {email, password, secret})` (`web/e2e/lib.mjs`), which compute the code with
`web/e2e/totp.mjs` (same algorithm in `node:crypto`; importing it checks the RFC 6238 vectors).
The step `two-factor` of the smoke test sets two-step up on the Security page (reading the key from the dialog and computing the
code with `totp.mjs`), logs out and in with the code and with a recovery code, and turns it off. The QR code is drawn by
`web/src/components/QrCode.tsx` from `qrcode-generator`, which loads only when the setup dialog opens.

## Go tests

Integration tests get their database from `pkg/dbtest`: it migrates once per test binary into a
template database and each test clones it (`CREATE DATABASE ... TEMPLATE`). A package that uses
`dbtest.New` needs `func TestMain(m *testing.M) { dbtest.Run(m) }`, which drops the template.

Test environments (`newEnv` in `pkg/api/helpers_test.go`) hash passwords with `bcrypt.MinCost`
through `api.Options`: at the production cost bcrypt under the race
detector took most of the 15 minutes the `pkg/api` suite needed. Three tests keep the production
cost covered. `go test -race ./pkg/api` now takes about 1.5 minutes.

Test files of `pkg/api` are `package api_test` (the HTTP API through `newEnv`) unless they need
package internals; those end in `_internal_test.go`. Shared helpers live in `helpers_test.go`.

`newEnv` also leaves out the background workers (notification jobs, Trello imports, link
previews) with `api.Options.NoWorkers`; tests that need them pass `withWorkers(fetcher)`. The
other variations are options too (`withConfig`, `withLimits`, `withOptions`,
`withProductionPasswordCost`).

Tests never change package-level variables: settings that tests vary (bcrypt cost, download
budgets of Trello imports, the link preview quota) are fields of `api.Options`, so that each test
server carries its own and tests can run side by side.

Every test in `pkg/api` calls `t.Parallel()` and has its own database, so `go test` runs as many
at once as `GOMAXPROCS` (`-parallel` changes that). Each test pool is capped at 4 connections;
`make test` starts Postgres with `max_connections=300` for a many-core machine (CI has 4 cores
and the default 100). Do not add package-level state to tests; put it in the test's `env`. Times
under `-race`: `pkg/api` took 15 minutes before this work, about 25 seconds on 4 cores now.
