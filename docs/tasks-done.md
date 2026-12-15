# Done tasks

1. **Backend + deployment skeleton** (2026-12-15). Go server from go-template, Postgres schema
   and migrations, auth, teams, boards, lists, cards, labels, members, checklists, comments API
   with permissions; Containerfiles, nginx, `deploy/pod.yaml`, Makefile; integration tests.
   Reviewed by Sonnet and GPT 6.1 Sol; race fixes and known limitations in docs/design.md.
2. **Frontend MVP** (2026-12-15). React SPA: login/register, home, create board, board view
   with drag and drop, card detail, teams, board settings, light/dark theme, phone layout;
   `make e2e` headless browser check.
3. **Live updates** (2026-12-15). Board changes reach everybody viewing the board without a
   reload: Postgres NOTIFY from the handlers, one LISTEN connection and in-process hub per
   server, SSE endpoint `GET /api/boards/{id}/events`, frontend refetch; see "Live updates" in
   docs/design.md.
4. **Archive, search and filters** (2026-12-15). Archived items view, global card search, board filter by
   label/member/due. Also the gaps found while building the frontend: delete for good
   for archived lists, a list of archived boards to restore, board members should say whether
   they are explicit or come from the team (the UI can't change team-derived roles), and the list
   rename should roll back when the PATCH fails.
