# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

0.6.0 and 0.7.0 are released (2026-12-17). What is left are small items from the reviews:

1. **Chat messages lost during a history load.** A message that arrives by event (or is the
   user's own send) while a history page is being fetched (first load, resync, path change) is
   missing from that page and dropped when it lands; `update` also does nothing while the history
   is still null. Pre-existing; keep messages newer than the page's newest that arrived meanwhile,
   and register the own send (review of `claude/automation-polish`, 2026-12-17).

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
