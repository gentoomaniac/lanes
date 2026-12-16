# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Duplication follow-ups** (GPT 6.1 Sol duplication review, ~/.cache findings 3-9): one
   channel/thread history loader, member rows with the bot badge everywhere, a shared user
   search with stale-answer guard, one activity feed, one chat ref resolver, one copy button
   that works over HTTP, one admin cursor listing.
2. **Parse the last raw request ids** (Opus review, 2026-12-16): the board create
   `owner_team_id`, the Trello import's mapped user ids and team id, and mentioned user ids from
   comment text still reach the code unparsed (tx_plan lower-cases them for the lock order).
   Parse them with parseID where they enter, then drop `lowerAll` in tx_plan.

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
- Board and card templates
- Personal inbox, automation rules
- Chat attachments, typing indicators (user wants them, 2026-12-15; chat reactions came with the emoji reactions)
