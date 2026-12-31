# CI and releases

GitHub Actions, workflows in `.github/workflows/`.

## What runs when

| Workflow | Trigger | Jobs |
| --- | --- | --- |
| `tests.yaml` | pull requests, by hand (`workflow_dispatch`) | `changes` decides whether the PR touches more than `*.md`, `docs/` and `LICENSE`; only then do the other jobs run (skipped jobs count as passed for the required checks). `tests`: gofumpt (pinned, same version as `make fmt-check`), `go vet`, `go build ./cmd/...`, `make test-ci` (`go test -race ./...`) against a `postgres:17` service container (pulled from Google's Docker Hub mirror `mirror.gcr.io`: Docker Hub refused the runners' anonymous pulls on 2026-12-16, and `public.ecr.aws` answered "Data limit exceeded" on 2026-12-31). `web`: `npm ci`, lint (oxlint), type check, unit tests, build. `smoke`: builds the server and the frontend, starts them against a `postgres:17` service container and runs `web/e2e/ci-smoke.mjs` (puppeteer on the runner's Chrome: register, log out and in, create a board, a list and a card, open the card; a few minutes in all). It is not a required check; the full walk-through stays `make e2e`. A new push to a PR cancels the run of its old head. |
| `releases.yaml` | push of a `v*` tag | `release` (goreleaser) and `images` (ghcr) in parallel. No tests. |

## Pull requests

The Go tests take about 15 minutes under race, so they run once per change, not on every push
and not again at release:

1. A change goes to GitHub as a branch with a pull request against `main`.
2. `tests.yaml` runs on the PR. When the PR is behind `main`, it is rebased first, so the tested
   head is exactly what lands. Branches are never force-pushed: the rebased branch goes up
   under a new name with a new PR, and the old PR is closed.
3. The PR is merged with GitHub's rebase merge (`gh pr merge --rebase`): the commits land on
   `main` one by one, without a merge or squash commit, so atomic commits stay as they are. The
   commit ids change, the content is the tested one because the branch had to be up to date.
4. Bookkeeping that only touches docs (TASKS.md, `docs/`) goes on the PR branch before it is
   opened, so `main` doesn't move under the next PR.

A tag therefore points at a commit whose PR passed, and the release only builds. To test `main`
or any branch by hand: `gh workflow run tests.yaml --ref <branch>`.

`make test-ci` is `make test` without the throwaway podman container: it uses the Postgres that
`TEST_DATABASE_URL` points at and fails if the variable is unset (without it the integration
tests would silently skip). It runs the whole suite with the race detector in about 30 seconds
on 4 cores (`taskset -c 0-3`), most of it `pkg/api`; see [development.md](development.md) for why.
`actions/setup-go` caches the module and build caches by default, so the job needs no extra cache
step, and one job is enough: there is no reason to split the Go tests or to drop `-race` from a
package.

## Cutting a release

```sh
git tag v0.1.0
git push github v0.1.0
```

The release is a commit on `main` whose `docker-compose.yml` has the new version as the default
of `LANES_VERSION` (it appears in both image names), so that the compose file of a tag pulls the
images of that tag. Merge that change as a pull request, then tag the commit that lands on `main` at once: the
images are pushed by the tag's workflow run, so until it has finished (a few minutes) `docker
compose pull` on `main` asks for images that do not exist yet.

The `release` job runs goreleaser (`.goreleaser.yaml`): static `lanes` binaries for linux
amd64 and arm64 (plain binary and `tar.gz`), `sha256sums.txt` and a changelog, attached to a
GitHub release. The `images` job builds `deploy/Containerfile.server` and
`deploy/Containerfile.web` for linux/amd64 and linux/arm64 with buildx, without QEMU: the build
stages run on the runner's platform (`FROM --platform=$BUILDPLATFORM`; Go cross-compiles with
`GOOS`/`GOARCH` from `TARGETOS`/`TARGETARCH`, the web build is the same files everywhere) and the
final stages only copy, so arm64 needs no emulation. It pushes

- `ghcr.io/gentoomaniac/lanes-server:{version}` and `:latest`
- `ghcr.io/gentoomaniac/lanes-web:{version}` and `:latest`

`{version}` is the tag without the `v` (`v0.1.0` gives `0.1.0`). The server image gets it as
the build arg `VERSION` (and the commit SHA as `COMMIT`), which the Containerfile turns into
`-X main.version` and `-X main.commit`. The web image gets the same two build args, which its
Containerfile passes to the Vite build as `VITE_LANES_VERSION` and `VITE_LANES_COMMIT`. Instance
admins see both builds at the bottom of the General tab of the server settings and on the
Overview tab, with a warning when they differ. A build without the args says "development
build". The images use
`build-push-action` instead of goreleaser's `dockers` because the Containerfiles build from
source, while goreleaser's dockers expect a prebuilt binary in the build context.

Preview the binaries locally without publishing: `goreleaser release --snapshot --clean
--skip=publish`.

## Repository settings

- A ruleset protects `main`: pull request required (rebase merge only), the checks `tests`
  and `web` required on an up-to-date branch, linear history, no force pushes or deletion.
  Docs-only PRs pass the checks within a minute because the test jobs are skipped.
- Settings, Actions, General, Workflow permissions: the workflows request `contents: write`
  and `packages: write` themselves, so "Read repository contents and packages" as the default
  is fine, but Actions must be enabled.
- The first push creates the ghcr packages as private. Under the package settings, connect
  them to the repository and set the visibility to public if the compose file should pull
  without login.
