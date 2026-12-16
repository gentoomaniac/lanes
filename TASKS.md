# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Backup, restore and upgrades** (architecture review 2026-12-15). A documented and tested
   backup/restore of PostgreSQL and the file store together (`make backup` / `make restore`), a
   pre-upgrade backup step, disk-space checks before uploads and an offline orphan-file cleanup
   command. Pin matching server/web versions in compose instead of `latest`.
2. **Architecture quick wins** (architecture review 2026-12-15): send board and chat NOTIFY
   inside the mutation transaction; request-generation guards so old board/card responses can't
   overwrite newer state; split cheap channel authorization from unread counts; page card
   comments and chat replies; request logs with route, status and duration; a short browser
   smoke job in CI.
3. **Simplify for one process** (architecture review 2026-12-15, see "Scale target"): drop the
   multi-server Trello import ownership, heartbeats and reaping, and the notification-job leader
   election; keep batching, deadlines and visible failure of interrupted imports.
4. **Bot accounts** (user, 2026-12-15: "a separate user type"). Token-only users owned by a
   person or a team (team bots managed by team admins), with scoped tokens and board/team
   membership; admins and owners can disable them. After API tokens.
5. **Per-user storage quota** (user, 2026-12-15). Server setting: attachment storage per user in
   MiB (default unlimited), with per-user overrides in the admin Users tab. Storage counts the
   attachment and photo bytes a user uploaded. Over the limit, uploading gets a clear 403 naming
   the limit; existing data stays. The usage shows in the user's settings and the admin Users
   tab. No limit on boards per user (user: "skip the limited boards, there is likely no real use
   case for it").
6. **New card view** (asked by the user 2026-12-15, after a screenshot of the Trello Android
   card view; attachments are done). Card activity section, quick actions row, compact header
   with board/list and Move, phone layout with full-width rows. See "Card view" in
   docs/design.md.
7. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email. Then Google, then GitHub
   (OAuth2 adapter), in that order (user, 2026-12-15).
8. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting and secure cookies (trusted
   proxy headers are done). With a command-line flag Lanes serves TLS itself with a self-signed certificate
   (user, 2026-12-15), which also brings HTTP/2.
9. **Browser notifications** (user, 2026-12-15: "browser notifications for chat and card
   updates etc.; which notifications to send can be set in the user settings"). Desktop/system
   notifications through the browser's Notification API while Lanes is open in any tab, fed by
   the `notification` and `chat` frames of `GET /api/me/events`; one tab shows them (no
   duplicates across tabs), clicking one focuses the tab and opens the card or chat. Per-user
   settings on the profile page, per kind: chat messages in my channels, @mentions, card
   updates on watched cards, added to card/board/team, due soon; plus "only when the tab is
   hidden". Needs a secure context (HTTPS or localhost), so on the LAN it works once TLS is on
   (reverse proxy or the self-signed flag); the settings page says so when unavailable. Web Push
   (notifications with no tab open, service worker + VAPID keys) is a later step. After
   notifications merges.
10. **User activity for admins** (user, 2026-12-15). "Last active" next to last login in the
   Users tab, sorting, "inactive for more than N days" filter. Small; any time.
11. **Instance audit log** (user, 2026-12-15: "an audit log so that you can see recent
   activity"). Security and admin events plus every setting change (server, board,
   team, account; old and new value), admin tab, retention setting. After the admin boards
   panel (its admin_* activity rows move here).
12. **Board activity view** (user, 2026-12-15: "the board owner can set what is shown to
   whom"). Activity panel per board and card, visibility per editors / viewers / world set by
   the owner. After notifications and board ownership and access.
13. **Server metrics** (user, 2026-12-15). Prometheus `/metrics` behind a token, admin
   Overview tab with a few numbers.
14. **Settings pages with a sidebar** (user, 2026-12-15, screenshot of a settings sidebar with
   "Personal settings" and "Workspace" sections). `/settings/...` replaces the profile dialog:
   Personal (Profile, Activity = my recent activity, Cards = cards I'm on across boards,
   Settings = notifications, auto-watch and appearance, Applications = API tokens, bots and
   connected Trello as those land) and one section per team I'm in (Boards, Members, Settings),
   replacing the team page layout. Sections for unbuilt features appear when they are built.
15. **Login throttling for real accounts** (Sol review 2026-12-16, non-blocking). When the
   account limiter is full (50,000 live keys), untracked keys get no per-account limit. Keep
   separate counters for existing accounts after the lookup and before bcrypt, so made-up
   emails can't use up their room; weigh the enumeration trade-off.
16. **Flaky e2e start** (2026-12-16). `make e2e` sometimes fails at once with
   ERR_CONNECTION_REFUSED or ERR_INTERNET_DISCONNECTED on the e2e web port (seen three times by
   workers, a rerun passes). Wait for the web container to answer before the first page load,
   and make sure parallel e2e runs get their own ports.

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
