# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Release 0.6.0.** Version bump through a PR, tag v0.6.0, push to both remotes, then ask
   the `puppet` session to deploy it. Waits for the user's OK (question on the board).
2. **Flaky e2e steps.** `notifications` (waits for a read entry) and `reconnect` (waits for
   the settings page) each timed out once in a full run and passed alone; logs in
   `~/.cache/trello-work/merge-logs/*-flake-1.checks`. Outcome-based waits, no load runs.
3. **Follow-ups from the refactoring reviews** (board card "Follow-ups from the refactoring
   reviews").
4. **List automation: "when a card is added to this list"** (user, 2026-12-17; 0.7.0). Actions:
   move, copy, labels, members, due date, archive, and an emoji marker that linked cards show.
   Nothing else from Trello's automation (user: "leave out everything else"). The plan gets a
   Sol or Opus review before work starts.
5. **Release 0.7.0** after the list automation.

## Later

- **Linked Trello boards** (user idea, 2026-12-15): mirror Trello boards one way, later two-way
  sync; see "Linked Trello boards" in docs/design.md. Conflicts: user-chosen merge behaviour,
  default an error naming the conflicting Trello change. After the Trello account import.
- **Sync with GitHub Projects** (user idea, 2026-12-16): one board, one GitHub Project (v2).
  First step: GitHub is a read-only mirror of the Lanes board, set up by the board owner with
  their own token; Lanes pushes cards (draft items or issues), lists as the Status field,
  labels, due dates and descriptions over the GraphQL API, outbound only; members and comments
  stay internal; mirroring a non-public board asks for confirmation. Later: issues and comments
  back from GitHub. Same sync engine as linked Trello boards.
- **Personal inbox** (first feature list, 2026-12-14): a private place for quick ideas, mails
  or links as cards, moved onto a board later. Not planned; ask the user whether and how first.
