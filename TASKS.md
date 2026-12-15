# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Chat** (asked by the user 2026-12-15). Collapsible chat side panel with channels, history,
   threads, `#card` links and `@mentions`; see "Chat" in docs/design.md.
2. **Card dependencies** (asked by the user 2026-12-15, "definitely needed"). Jira-like links
   between cards with editable link types: global ones by instance admins, board-specific ones
   by board members; seeded blocks / is blocked by, relates to, is parent of / is sub-task of.
   "Done list" flag, "Blocked" badge, cycle check, linked cards section, filters. See "Card
   links" in docs/design.md.
3. **Activity log and notifications.** Board/card activity, @mentions (cards and chat), watch.
4. **Attachments and the new card view** (asked by the user 2026-12-15, after a screenshot of
   the Trello Android card view). Attachments through a pluggable storage interface, first
   backend files on disk in a bind-mounted host directory (upload, image preview, set as cover,
   board background photos), card activity section, quick actions row, compact header with
   board/list and Move, phone layout with full-width rows. See "Card view" in docs/design.md.
5. **Registration modes** (user, 2026-12-15). Open / invite-only / admin-created accounts,
   chosen in a server settings page; invite links; admin password reset and deactivation. See
   "Registration modes" in docs/design.md.
6. **Repo presentation** (user, 2026-12-15). Artwork (logo, banner) and a README that shows the
   project's state (features done and planned, screenshots, how to run).
7. **External boards** (user, 2026-12-15). Rename "public" visibility to "external" (API,
   migration, UI, docs); search option "include external boards".
8. **Login via OIDC / SSO** (user, 2026-12-15). Generic OIDC issuer configured in server
   settings; local accounts as fallback; link accounts by email.
9. **SMTP email** (user, 2026-12-15). Server settings for SMTP; invite mails, password reset,
   notification mails.
10. **Reverse proxy / TLS** (user, 2026-12-15). Public URL setting, secure cookies, trusted proxy
    headers; optional TLS in nginx with a provided certificate.
11. **Go module path** (2026-12-15). Rename `github.com/gentoomaniac/trello` to
    `github.com/gentoomaniac/lanes` to match the repos. Run when no worker branch is open, as it
    touches every Go import.

## Later

- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
