# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Activity log and notifications** (notifications detailed by the user 2026-12-15). Board and
   card activity, notification bell and panel, watch/unwatch cards, lists and boards, auto-watch
   settings, @mentions (cards and chat), due-soon. See "Notifications" in docs/design.md.
2. **New card view** (asked by the user 2026-12-15, after a screenshot of the Trello Android
   card view; attachments are done). Card activity section, quick actions row, compact header
   with board/list and Move, phone layout with full-width rows. See "Card view" in
   docs/design.md.
3. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email. Then Google, then GitHub
   (OAuth2 adapter), in that order (user, 2026-12-15).
4. **SMTP email** (user, 2026-12-15). Server settings for SMTP; invite mails, password reset,
   notification mails.
5. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting, secure cookies, trusted proxy
   headers. With a command-line flag Lanes serves TLS itself with a self-signed certificate
   (user, 2026-12-15), which also brings HTTP/2.
6. **Upload limit in server settings** (user, 2026-12-15). Instance admins change the
   attachment size limit (default 25 MB) on the server settings page; `MAX_UPLOAD_MB` is the
   initial value. nginx must allow the largest configurable size.
7. **Admin boards panel** (user, 2026-12-15: "admin panel needs a way to see and manage
   boards"). A "Boards" tab in /admin listing every board (title, team or owner, visibility,
   members, cards, last activity, archived) with search and filters; instance admins archive,
   restore, delete, change visibility, move to a team or transfer ownership. Reading a board's
   content still needs adding yourself as a member (one click, recorded in the activity log).
8. **Board ownership and access** (user, 2026-12-15). Owner (account or team) and creator per
   board; people and teams as members, all members equal; only the owner deletes, changes
   visibility and transfers; visibility members | instance ("Public") | world (with link,
   without login), replacing public boards and board roles. Covers the earlier "external
   boards" and "team admins manage all team boards" tasks. See "Board ownership and access" in
   docs/design.md. After notifications and the admin boards panel merge (both build on the
   current roles and get adapted here).

## Later

- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
