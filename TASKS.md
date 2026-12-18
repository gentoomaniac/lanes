# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

0.6.0, 0.7.0 and 0.8.0 are released (2026-12-17). Open, in the board's ToDo order:

1. **Sync with GitHub Projects** (LT-61; user idea 2026-12-16, issues first by the user 2026-12-17):
   cards mirror as issues in one repo, added to a GitHub Project (v2), push only. Plan: "GitHub
   Projects sync (planned)" in docs/design.md. Step 0 is a spike against GitHub with the user's
   token and a scratch repo and project (a user task on the board); building waits for it.
2. **Live board overview and cards page** (LT-123; user 2026-12-17: "The board overview doesn't
   update automatically. And I'd guess the cards overview not either?!"): plan approved (Opus, two
   rounds), build in its 6 commits with Sonnet and Sol reviews (live events must not reveal boards).
3. **SSO back-channel logout** (LT-113; user 2026-12-17: build the design doc's "not built" items,
   except syncs to other services): RP-initiated logout, the group sync for teams, admin from groups
   and the suggestions are built (plan commits 1 to 3 and 5 to 8). Only the back-channel commit is
   left; it waits for the provider's logout-token shape (LT-121, question 8).
4. **Summary email** (LT-126; user 2026-12-18: "Add an option for a daily summary email", then
   "configurable if so boards or only specific ones etc"): plan approved (Opus, three rounds),
   build in its 9 commits with Sonnet reviews; access at send time gets a Sol review.
5. **Account security** (LT-129 sessions, LT-127 data export, LT-128 two-step verification; user
   2026-12-17): plan "Account security (planned)" in docs/design.md approved (Opus five rounds, Sol
   four). Build in that order, each in its plan's commits, with Sonnet and Sol reviews.

Dropped: **Linked Trello boards** (user, 2026-12-17: "won't do").

## Later

Nothing parked; new ideas go on the board (ToDo or Backlog).
