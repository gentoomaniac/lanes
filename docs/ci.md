# CI and releases

GitHub Actions, workflows in `.github/workflows/`.

## What runs when

| Workflow | Trigger | Jobs |
| --- | --- | --- |
| `tests.yaml` | push to any branch (not `v*` tags), pull requests, `workflow_call` | `tests`: gofumpt (pinned, same version as `make fmt-check`), `go vet`, `go build ./cmd/...`, `make test-ci` (`go test -race ./...`) against a `postgres:17` service container. `web`: `npm ci`, type check, build. |
| `releases.yaml` | push of a `v*` tag | `tested` checks for a green "Run Tests" run of the tagged commit; only without one does `tests` (the workflow above, reused) run. Then in parallel `release` (goreleaser) and `images` (ghcr). |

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

- Settings, Actions, General, Workflow permissions: the workflows request `contents: write`
  and `packages: write` themselves, so "Read repository contents and packages" as the default
  is fine, but Actions must be enabled.
- The first push creates the ghcr packages as private. Under the package settings, connect
  them to the repository and set the visibility to public if the compose file should pull
  without login.
