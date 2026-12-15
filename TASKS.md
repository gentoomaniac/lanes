# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Board ownership and access** (user, 2026-12-15). Owner (account or team) and creator per
   board; people and teams as members, all members equal; only the owner deletes, changes
   visibility and transfers; visibility members | instance ("Public") | world (with link,
   without login), replacing public boards and board roles. Covers the earlier "external
   boards" and "team admins manage all team boards" tasks. See "Board ownership and access" in
   docs/design.md. Board roles become editor | viewer (observer renamed, user 2026-12-15).
   Board settings show owner-only options read-only to the other members (user 2026-12-15).
   After
   notifications and the admin boards panel merge (both build on the
   current roles and get adapted here).
2. **User avatars** (user, 2026-12-15: "Members should be able to set avatars"). Upload in the
   profile (PNG, JPEG, GIF, WebP; re-encoded to a 256 px square PNG), served with safe headers,
   initials as fallback, admins can remove one. In progress.
3. **Trello background photos** (user, 2026-12-15: "I didn't have attachments but photo
   backgrounds"). Imports download the board photo (scaled, from Trello's hosts) and set it as the
   board background instead of the nearest gradient; failure falls back with a warning. In
   progress.
4. **Link previews** (user, 2026-12-15: "links showed previews in trello which would be nice to
   have"). Server-side fetch of og/twitter metadata and image behind an SSRF guard, cached and
   re-hosted, shown on card fronts and in the card modal; admin switch. In progress; needs a GPT
   6.1 Sol review (SSRF).
5. **Archive lane and panel** (user, 2026-12-15: "archived items shouldn't show in the board
   settings. Make it a special swim lane that is by default hidden but can be made visible in the
   board settings"; "make it a board setting"; "Users can also open the archive with a search as
   a side panel" like Trello's activity panel). A read-only last column "Archive" with archived
   cards and lists (open, restore, delete for good), shown when the board setting is on (default
   off); a searchable Archive side panel from the board menu (tabs Cards / Lists); the archived
   section leaves the board settings. The panel follows the user's Trello screenshot: it
   slides over the right side of the board (the board stays visible and scrollable), header
   with back arrow, title and close, tabs under it, items with avatar, text with links and a
   date; full width on phones. The same panel shell later hosts the board activity view.
   After board ownership (it rewrites the board settings).
6. **Board layout** (user, 2026-12-15, screenshot of a Trello board as the layout to improve
   upon, "without inbox, Jira button, power-ups"; wishlist: member icons). Board header: title,
   member avatar stack with "+N" (opens the member list), filter, star, visibility, share/members,
   menu. List headers with card counts and a "..." menu; card fronts with compact badges
   (watching, description, comments, attachments, checklist progress, due) and cover images;
   link cards show a preview. After board ownership merges (it rewrites the header and members)
   and after avatars.
7. **Bot accounts** (user, 2026-12-15: "a separate user type"). Token-only users owned by a
   person or a team (team bots managed by team admins), with scoped tokens and board/team
   membership; admins and owners can disable them. After API tokens.
8. **Per-user quotas** (user, 2026-12-15). Server settings: boards per user (default unlimited)
   and attachment storage per user in MiB (default unlimited), each with per-user overrides in
   the admin Users tab. Boards count the personal boards a user owns (team boards count toward
   no person); storage counts the attachment bytes a user uploaded. Over the limit: creating a
   board or uploading gets a clear 403 naming the limit; existing data stays. The usage shows
   in the user's settings and the admin Users tab.
9. **New card view** (asked by the user 2026-12-15, after a screenshot of the Trello Android
   card view; attachments are done). Card activity section, quick actions row, compact header
   with board/list and Move, phone layout with full-width rows. See "Card view" in
   docs/design.md.
10. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email. Then Google, then GitHub
   (OAuth2 adapter), in that order (user, 2026-12-15).
11. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting, secure cookies, trusted proxy
   headers. With a command-line flag Lanes serves TLS itself with a self-signed certificate
   (user, 2026-12-15), which also brings HTTP/2.
12. **Browser notifications** (user, 2026-12-15: "browser notifications for chat and card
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
13. **User activity for admins** (user, 2026-12-15). "Last active" next to last login in the
   Users tab, sorting, "inactive for more than N days" filter. Small; any time.
14. **Instance audit log** (user, 2026-12-15: "an audit log so that you can see recent
   activity"). Security and admin events plus every setting change (server, board,
   team, account; old and new value), admin tab, retention setting. After the admin boards
   panel (its admin_* activity rows move here).
15. **Board activity view** (user, 2026-12-15: "the board owner can set what is shown to
   whom"). Activity panel per board and card, visibility per editors / viewers / world set by
   the owner. After notifications and board ownership and access.
16. **Server metrics** (user, 2026-12-15). Prometheus `/metrics` behind a token, admin
   Overview tab with a few numbers.
17. **Settings pages with a sidebar** (user, 2026-12-15, screenshot of a settings sidebar with
   "Personal settings" and "Workspace" sections). `/settings/...` replaces the profile dialog:
   Personal (Profile, Activity = my recent activity, Cards = cards I'm on across boards,
   Settings = notifications, auto-watch and appearance, Applications = API tokens, bots and
   connected Trello as those land) and one section per team I'm in (Boards, Members, Settings),
   replacing the team page layout. Sections for unbuilt features appear when they are built.

## Later

- **Linked Trello boards** (user idea, 2026-12-15): mirror Trello boards one way, later two-way
  sync; see "Linked Trello boards" in docs/design.md. Conflicts: user-chosen merge behaviour,
  default an error naming the conflicting Trello change. After the Trello account import.
- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
