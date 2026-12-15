# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Live updates.** SSE per board fed by Postgres LISTEN/NOTIFY; the frontend applies events.
2. **Archive, search and filters.** Archived items view, global card search, board filter by
   label/member/due. Also the gaps found while building the frontend: delete for good
   for archived lists, a list of archived boards to restore, board members should say whether
   they are explicit or come from the team (the UI can't change team-derived roles), and the list
   rename should roll back when the PATCH fails.
3. **Activity log and notifications.** Board/card activity, @mentions, watch.

## Later

- Attachments and board background photos
- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- OIDC login, SMTP for invites and password reset
