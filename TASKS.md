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

2. **Activity log and notifications** (notifications detailed by the user 2026-12-15). Board and
   card activity, notification bell and panel, watch/unwatch cards, lists and boards, auto-watch
   settings, @mentions (cards and chat), due-soon. See "Notifications" in docs/design.md.
3. **New card view** (asked by the user 2026-12-15, after a screenshot of the Trello Android
   card view; attachments are done). Card activity section, quick actions row, compact header
   with board/list and Move, phone layout with full-width rows. See "Card view" in
   docs/design.md.
4. **External boards** (user, 2026-12-15). Rename "public" visibility to "external" (API,
   migration, UI, docs); search option "include external boards".
5. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email. Then Google, then GitHub
   (OAuth2 adapter), in that order (user, 2026-12-15).
6. **SMTP email** (user, 2026-12-15). Server settings for SMTP; invite mails, password reset,
   notification mails.
7. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting, secure cookies, trusted proxy
   headers. With a command-line flag Lanes serves TLS itself with a self-signed certificate
   (user, 2026-12-15), which also brings HTTP/2.
8. **Hidden blockers show Blocked** (user decision 2026-12-15). A card blocked by a card the
   viewer cannot read shows Blocked (and matches the blocked filter); the placeholder keeps
   hiding title, board and ids. See "Card links" in docs/design.md.
9. **Upload limit in server settings** (user, 2026-12-15). Instance admins change the
   attachment size limit (default 25 MB) on the server settings page; `MAX_UPLOAD_MB` is the
   initial value. nginx must allow the largest configurable size.

## Later

- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
