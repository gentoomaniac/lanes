# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

The refactorings from the code-quality review (2026-12-16, user: "Start 1)"); the reviewers'
reports with every location are in `~/.cache/trello-work/code-review/` (api-a-k.md, api-l-z.md,
go-other.md, web.md). No visible change for users.

1. **Shared helpers in the backend.** One "end all access" helper (password reset, sign out
   everywhere); one user column list; one LIKE escaper; `pageLimit`/`parseID`/`userIDOf` used
   everywhere; one `insertIdentity`; one settings table instead of six places per setting;
   `isUniqueViolation`, deactivated/password checks and the session cookie read shared.
2. **Test infrastructure.** One `newEnv(t, opts...)`; shared helpers (createList, createCard,
   waitFor, mustExec, fixtures) in helpers_test.go; typed accessors for decoded JSON; consistent
   test file names.
3. **Web hooks and component splits.** `useAction` + `<FormError>`, `useLoad`,
   `useRefreshOnEvent`, `patchBoard` in the board context; split BoardSettings, CardModal and the
   board context (UI state apart from board data).
4. **Split the e2e suite.** smoke.mjs into step modules with a shared context and step
   filtering; outcome-based waits instead of fixed sleeps; scoped expected errors; one helper
   module for smoke, ci-smoke and readme-shots.
5. **Split long handlers and mixed files.** patchUser, deleteTeam, createBoard, patchCard,
   login; oidc.go, link_previews.go, events.go and auth.go by concern; one pagination scheme
   where the API allows it.
6. **Card numbers and board slugs** (user, 2026-12-16: after the refactorings and 0.5.1;
   released as 0.6.0). Board slugs
   (changeable, old ones stay aliases, found only by members), card numbers per board,
   references made with the `#` completion in descriptions, comments and chat, numbers on the
   card face, in search, routes and MCP. Plan: "Card numbers and board slugs" in docs/design.md.
   Sol review: slug lookups, reference resolution and their access checks.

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
- Personal inbox, automation rules
