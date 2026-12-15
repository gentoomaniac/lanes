# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Archive, search and filters.** Archived items view, global card search, board filter by
   label/member/due. Also the gaps found while building the frontend: delete for good
   for archived lists, a list of archived boards to restore, board members should say whether
   they are explicit or come from the team (the UI can't change team-derived roles), and the list
   rename should roll back when the PATCH fails.
2. **Chat** (asked by the user 2026-12-15). Collapsible chat side panel with channels, history,
   threads, `#card` links and `@mentions`; see "Chat" in docs/design.md.
3. **Card dependencies** (asked by the user 2026-12-15, "definitely needed"). Jira-like links
   between cards with editable link types: global ones by instance admins, board-specific ones
   by board members; seeded blocks / is blocked by, relates to, is parent of / is sub-task of.
   "Done list" flag, "Blocked" badge, cycle check, linked cards section, filters. See "Card
   links" in docs/design.md.
4. **Activity log and notifications.** Board/card activity, @mentions (cards and chat), watch.
5. **Attachments and the new card view** (asked by the user 2026-12-15, after a screenshot of
   the Trello Android card view). Attachments (upload, image preview, set as cover), card
   activity section, quick actions row, compact header with board/list and Move, phone layout
   with full-width rows. See "Card view" in docs/design.md.
6. **Registration modes** (user, 2026-12-15). Open / invite-only / admin-created accounts,
   chosen in a server settings page; invite links; admin password reset and deactivation. See
   "Registration modes" in docs/design.md.
7. **Repo presentation** (user, 2026-12-15). Artwork (logo, banner) and a README that shows the
   project's state (features done and planned, screenshots, how to run).

## Later

- Board background photos
- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
- OIDC login, SMTP for invites and password reset
