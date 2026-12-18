# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

0.6.0, 0.7.0 and 0.8.0 are released (2026-12-17). Open, in the board's ToDo order:

1. **Sync with GitHub Projects** (LT-61; user idea 2026-12-16, issues first by the user 2026-12-17):
   cards mirror as issues in one repo, added to a GitHub Project (v2), push only. Plan: "GitHub
   Projects sync (planned)" in docs/design.md. Step 0 is a spike against GitHub with the user's
   token and a scratch repo and project (a user task on the board); building waits for it.
2. **SSO back-channel logout** (LT-113; user 2026-12-17: build the design doc's "not built" items,
   except syncs to other services): RP-initiated logout, the group sync for teams, admin from groups
   and the suggestions are built (plan commits 1 to 3 and 5 to 8). Only the back-channel commit is
   left; it waits for the provider's logout-token shape (LT-121, question 8).
3. **Account security** (LT-129 sessions, LT-127 data export, LT-128 two-step verification; user
   2026-12-17): plan "Account security (planned)" in docs/design.md approved (Opus five rounds, Sol
   four). Build in that order, each in its plan's commits, with Sonnet and Sol reviews. Sessions and the
   data export are built (LT-129, LT-127). Two-step: part 1 (plan commits 1-4, the enforced login
   step) is built; part 2 (5a-8, setup and the Security block) is left.

4. **MCP live updates** (LT-133; user 2026-12-18: "a second option for an agent"): plan "MCP live
   updates (planned, LT-133)" in docs/design.md approved (Opus one round, Sol three). Build its six
   commits in order, with Sonnet and Sol reviews; stdio first. Release v0.11.0 once it is on main
   (user, LT-131).

Dropped: **Linked Trello boards** (user, 2026-12-17: "won't do").

## Later

Nothing parked; new ideas go on the board (ToDo or Backlog).
