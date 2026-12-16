# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Login via Google and GitHub** (user, 2026-12-15). Generic OIDC is built; add Google
   (OIDC with its fixed issuer), then GitHub (OAuth2 adapter: no ID token, verified emails from
   the API), as further providers in `login_providers`.
2. **Instance audit log** (user, 2026-12-15: "an audit log so that you can see recent
   activity"). Security and admin events plus every setting change (server, board,
   team, account; old and new value), admin tab, retention setting. After the admin boards
   panel (its admin_* activity rows move here).
3. **Board activity view** (user, 2026-12-15: "the board owner can set what is shown to
   whom"). Activity panel per board and card, visibility per editors / viewers / world set by
   the owner. After notifications and board ownership and access.
4. **Settings pages with a sidebar** (user, 2026-12-15, screenshot of a settings sidebar with
   "Personal settings" and "Workspace" sections). `/settings/...` replaces the profile dialog:
   Personal (Profile, Activity = my recent activity, Cards = cards I'm on across boards,
   Settings = notifications, auto-watch and appearance, Applications = API tokens, bots and
   connected Trello as those land) and one section per team I'm in (Boards, Members, Settings),
   replacing the team page layout. Sections for unbuilt features appear when they are built.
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
- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
