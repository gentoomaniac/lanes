# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise.

1. **Backend + deployment skeleton.** Go server from go-template, Postgres schema and
   migrations, auth, teams, boards, lists, cards, labels, members, checklists, comments API
   with permissions; Containerfiles, nginx, `deploy/pod.yaml`, Makefile; integration tests.
2. **Frontend MVP.** React SPA: login/register, home (personal, team and starred boards),
   create board, board view with lists and cards and drag and drop, card detail modal,
   team management, board settings (background, visibility, members), light/dark theme.
3. **Live updates.** SSE per board fed by Postgres LISTEN/NOTIFY; the frontend applies events.
4. **Archive, search and filters.** Archived items view, global card search, board filter by
   label/member/due.
5. **Activity log and notifications.** Board/card activity, @mentions, watch.

## Later

- Attachments and board background photos
- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- OIDC login, SMTP for invites and password reset
