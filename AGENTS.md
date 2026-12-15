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
  `git@github.com:gentoomaniac/lanes.git`. The coordinator pushes `main` to **both** after each
  merge (user: "always push to both") with the git-ignored deploy key:
  `for r in origin github; do GIT_SSH_COMMAND="ssh -i /home/marco/git/trello/deploy_key -o IdentitiesOnly=yes" git push $r main; done`.
  Workers never push; worker branches stay local.
- After each push the coordinator checks that the GitHub "Run Tests" run for the new `main`
  goes green (`gh run list -R gentoomaniac/lanes -L 3`); a red run is fixed before the next
  merge.
