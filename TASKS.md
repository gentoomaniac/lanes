# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

0.6.0 and 0.7.0 are released (2026-12-17). Open:

1. **List automation follow-ups** (user answers on LT-101, 2026-12-17): position choice for move
   and copy, several rules per list with admin settings for rules per list and actions per rule,
   template boards copy their rules. Plan: "Follow-ups" in docs/design.md "List automation".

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
