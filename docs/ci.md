# CI and releases

GitHub Actions, workflows in `.github/workflows/`.

## What runs when

| Workflow | Trigger | Jobs |
| --- | --- | --- |
| `tests.yaml` | pull requests, by hand (`workflow_dispatch`) | `changes` decides whether the PR touches more than `*.md`, `docs/` and `LICENSE`; only then do the other two run (skipped jobs count as passed for the required checks). `tests`: gofumpt (pinned, same version as `make fmt-check`), `go vet`, `go build ./cmd/...`, `make test-ci` (`go test -race ./...`) against a `postgres:17` service container. `web`: `npm ci`, type check, unit tests, build. A new push to a PR cancels the run of its old head. |
| `releases.yaml` | push of a `v*` tag | `release` (goreleaser) and `images` (ghcr) in parallel. No tests. |

## Pull requests

The Go tests take about 15 minutes under race, so they run once per change, not on every push
and not again at release:

1. A change goes to GitHub as a branch with a pull request against `main`.
2. `tests.yaml` runs on the PR. When the PR is behind `main`, it is rebased first, so the tested
   head is exactly what lands. Branches are never force-pushed: the rebased branch goes up
   under a new name with a new PR, and the old PR is closed.
3. `main` is fast-forwarded to the PR head (`git merge --ff-only`) and pushed; GitHub then marks
   the PR as merged. No merge or squash commits, so atomic commits stay as they are.
4. Bookkeeping that only touches docs (TASKS.md, `docs/`) goes on the PR branch before it is
   opened, so `main` doesn't move under the next PR.

A tag therefore points at a commit whose PR passed, and the release only builds. To test `main`
or any branch by hand: `gh workflow run tests.yaml --ref <branch>`.

`make test-ci` is `make test` without the throwaway podman container: it uses the Postgres that
`TEST_DATABASE_URL` points at and fails if the variable is unset (without it the integration
tests would silently skip).

## Cutting a release

```sh
git tag v0.1.0
git push github v0.1.0
```

The `release` job runs goreleaser (`.goreleaser.yaml`): static `lanes` binaries for linux
amd64 and arm64 (plain binary and `tar.gz`), `sha256sums.txt` and a changelog, attached to a
GitHub release. The `images` job builds `deploy/Containerfile.server` and
`deploy/Containerfile.web` for linux/amd64 and linux/arm64 with buildx (QEMU for the foreign
architecture) and pushes

- `ghcr.io/gentoomaniac/lanes-server:{version}` and `:latest`
- `ghcr.io/gentoomaniac/lanes-web:{version}` and `:latest`

`{version}` is the tag without the `v` (`v0.1.0` gives `0.1.0`). The images use
`build-push-action` instead of goreleaser's `dockers` because the Containerfiles build from
source, while goreleaser's dockers expect a prebuilt binary in the build context.

Preview the binaries locally without publishing: `goreleaser release --snapshot --clean
--skip=publish`.

## Repository settings

- Branch protection on `main`: the checks `tests` and `web` are required, with "Require branches
  to be up to date". Pushing `main` then only works for a commit whose checks passed, so the
  fast-forward to a green PR head goes through and an untested commit is refused. Docs-only
  changes go through a PR too; their checks are skipped within a minute.

- Settings, Actions, General, Workflow permissions: the workflows request `contents: write`
  and `packages: write` themselves, so "Read repository contents and packages" as the default
  is fine, but Actions must be enabled.
- The first push creates the ghcr packages as private. Under the package settings, connect
  them to the repository and set the visibility to public if the compose file should pull
  without login.
