# Agent rules for this project

Global rules (`~/.claude/CLAUDE.md`, `~/git/claude/docs/workflow.md`) apply; this file adds the
project specifics.

- Read [docs/design.md](docs/design.md) before changing code; update it in the same commit when
  a decision changes. Keep the user docs in `docs/` current in the same commit too: settings and
  env vars in docs/configuration.md, commands in docs/development.md. The README stays short
  (pitch, status, screenshots, quick start, links).
- Questions for the user go to [QUESTIONS.md](QUESTIONS.md) with the default taken. The task
  queue is [TASKS.md](TASKS.md).
- Workers run in the worktree the agent isolation creates (`.claude/worktrees/agent-<id>`,
  git-ignored) on branch `claude/<task>`.
- `TASKS.md`, `docs/tasks-done.md` and `QUESTIONS.md` are owned by the coordinator, who updates
  them at integration; workers don't touch them. Review findings go back to the worker that
  wrote the branch.
- Critical paths (auth, permissions, anything filtering by access) get a GPT 6.1 Sol review on
  top of the Sonnet review.
- Scratch output goes to `~/.cache/trello-work/<task>/`, never `/tmp`.
- Checks: `make check` (Go vet + tests against a throwaway Postgres container, frontend
  type check + build). Test containers use unique names and are removed afterwards. Never touch
  the running app's pod or its volume `lanes-pgdata` from tests.
- The host already runs another Postgres on `127.0.0.1:5432` (`ows-postgres`); don't use or
  publish that port. Test Postgres publishes a random free port.
- The coordinator runs `make up` after merges; workers don't restart the live pod.
- Remotes (given by the user 2026-12-15): `origin` =
  `ssh://git@git.srv.gentoomaniac.net:222/marco/lanes.git`, `github` =
  `git@github.com:gentoomaniac/lanes.git`. Push with the git-ignored deploy key:
  `GIT_SSH_COMMAND="ssh -i /home/marco/git/trello/deploy_key -o IdentitiesOnly=yes" git push ...`.
  Workers never push; worker branches stay local until the coordinator opens their PR.
- Changes reach `main` through pull requests on GitHub (user, 2026-12-16: tests run on PRs, not
  on every push or at release; see docs/ci.md). A ruleset protects `main`: a PR is required
  (rebase merge only), the checks `tests` and `web` must pass on a branch that is up to date,
  no force pushes. After review and the local checks the coordinator adds the bookkeeping
  commit (TASKS.md, docs/tasks-done.md) to the branch, pushes it to `github` as `claude/<task>`,
  opens the PR with `gh pr create`, waits for the checks (`gh pr checks --watch`), merges with
  `gh pr merge --rebase --delete-branch`, then `git fetch github && git merge --ff-only
  github/main` locally and pushes `main` to `origin` (user: "always push to both"). A red PR run
  is fixed on the branch.
- When `main` moved under an open PR, it is rebased so the tested head is what lands, and the
  PR branch is force-pushed (`git push --force-with-lease`; user, 2026-12-16: "You are allowed
  to force push branches"). `main` itself is never force-pushed.
- Local checks before a PR: `make check` and `make e2e` on the tip. The PR run covers the race
  tests (`go test -race`), so the local race run is only needed when the change is about
  concurrency.
- Every change goes through a PR, docs-only ones included (their checks are skipped in a minute).
