# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Global cap for anonymous board reads** (Opus review of the resource limits, 2026-12-16): the
   per-address limit doesn't bound parallel reads from many addresses; a worst-case world board
   is ~45 MB JSON per read. A small global gate or a short-lived cached answer for anonymous
   `GET /api/boards/{id}`.
2. **Read deadline for `/mcp` bodies** (same review): `http.TimeoutHandler` hides the
   connection, so the body read deadline silently fails there (token holders only).
3. **Archive panel e2e race** (Sonnet review, 2026-12-16): after `setViewport` back to desktop,
   `web/e2e/smoke.mjs` (~1130-1141) can click the archive button of the page before the reload;
   wait for the reload (a window marker or `waitForNavigation`) before clicking.
4. **Duplication follow-ups** (GPT 6.1 Sol duplication review, ~/.cache findings 3-9): one
   channel/thread history loader, member rows with the bot badge everywhere, a shared user
   search with stale-answer guard, one activity feed, one chat ref resolver, one copy button
   that works over HTTP, one admin cursor listing.
5. **History follow-ups** (Sol history review): card and team PATCH answers built inside the
   checked transaction; async UI guards (CardModal answer for another card, chat event fetch
   order, loadError reset); UUID case via one ParseID (self-removal with an upper-case id gets
   403); legacy comment paging with a deleted anchor; archived cards' `watching`.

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
