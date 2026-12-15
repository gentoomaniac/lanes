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
3. **External boards** (user, 2026-12-15: "public is actually just a setting on boards").
   Visibility becomes private | team only; "external" is a separate board setting (boolean) that
   makes any board readable without login by link, read-only. Migration turns `public` boards
   into external ones (private for personal boards, team for team boards); API, permissions,
   UI, importer ("mark external"), admin boards panel and docs follow. Search option "include
   external boards".
4. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email. Then Google, then GitHub
   (OAuth2 adapter), in that order (user, 2026-12-15).
5. **SMTP email** (user, 2026-12-15). Server settings for SMTP; invite mails, password reset,
   notification mails.
6. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting, secure cookies, trusted proxy
   headers. With a command-line flag Lanes serves TLS itself with a self-signed certificate
   (user, 2026-12-15), which also brings HTTP/2.
7. **Upload limit in server settings** (user, 2026-12-15). Instance admins change the
   attachment size limit (default 25 MB) on the server settings page; `MAX_UPLOAD_MB` is the
   initial value. nginx must allow the largest configurable size.
8. **Admin boards panel** (user, 2026-12-15: "admin panel needs a way to see and manage
   boards"). A "Boards" tab in /admin listing every board (title, team or owner, visibility,
   members, cards, last activity, archived) with search and filters; instance admins archive,
   restore, delete, change visibility, move to a team or transfer ownership. Reading a board's
   content still needs adding yourself as a member (one click, recorded in the activity log).
9. **Team boards and team admins** (user, 2026-12-15: "boards visible in the team, team admin
   that can manage the team's internal boards"; confirmed: "team admin can see and manage all
   team boards"). The team page lists the team's boards; team owners/admins get board admin on
   every board of the team, private ones included, and manage them from the team page (rename,
   archive, delete, visibility, members). After notifications (it changes the board role rule
   that watching relies on). Do it together with external boards (item 3), which touches the
   same role rule.

## Later

- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
