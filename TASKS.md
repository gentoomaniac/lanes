# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Live update connections** (found 2026-12-15 by the importer and registration e2e runs;
   affects real users with three or more tabs open). Each tab holds two SSE streams (board,
   chat) over HTTP/1.1, and browsers allow six connections per origin, so three open tabs (or
   pages kept in the back/forward cache) stall every further request. Close the streams on
   `pagehide` and reopen on `pageshow`, merge the chat stream into the planned
   `GET /api/me/events`, and serve HTTP/2 where TLS is on (reverse proxy task). Then drop the
   `--disable-features=BackForwardCache` workaround in `web/e2e/smoke.mjs`.

2. **Card dependencies** (asked by the user 2026-12-15, "definitely needed"). Jira-like links
   between cards with editable link types: global ones by instance admins, board-specific ones
   by board members; seeded blocks / is blocked by, relates to, is parent of / is sub-task of.
   "Done list" flag, "Blocked" badge, cycle check, linked cards section, filters. See "Card
   links" in docs/design.md.
3. **Activity log and notifications** (notifications detailed by the user 2026-12-15). Board and
   card activity, notification bell and panel, watch/unwatch cards, lists and boards, auto-watch
   settings, @mentions (cards and chat), due-soon. See "Notifications" in docs/design.md.
4. **Attachments and the new card view** (asked by the user 2026-12-15, after a screenshot of
   the Trello Android card view). Attachments through a pluggable storage interface, first
   backend files on disk in a bind-mounted host directory (upload, image preview, set as cover,
   board background photos), card activity section, quick actions row, compact header with
   board/list and Move, phone layout with full-width rows. See "Card view" in docs/design.md.
5. **Registration modes** (user, 2026-12-15). Open / invite-only / admin-created accounts,
   chosen in a server settings page; invite links; admin password reset and deactivation. See
   "Registration modes" in docs/design.md.
6. **External boards** (user, 2026-12-15). Rename "public" visibility to "external" (API,
   migration, UI, docs); search option "include external boards".
7. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email.
8. **SMTP email** (user, 2026-12-15). Server settings for SMTP; invite mails, password reset,
   notification mails.
9. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting, secure cookies, trusted proxy
   headers; optional TLS in nginx with a provided certificate.
10. **Go module path** (2026-12-15). Rename `github.com/gentoomaniac/trello` to
   `github.com/gentoomaniac/lanes` to match the repos. Run when no worker branch is open, as it
   touches every Go import.
11. **Trello importer** (user, 2026-12-15). Import a Trello board JSON export into a new board,
   with a member mapping step; optional Trello API key/token to download attachment files. See
   "Trello import" in docs/design.md.

## Later

- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
