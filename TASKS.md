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
3. **SSO group claims and back-channel logout** (LT-113; user 2026-12-17: build the design doc's
   "not built" items, except syncs to other services): RP-initiated logout and the group sync
   for teams are built (commits 1 to 3, 5 and 6 of the plan). Next admin from groups (commit 7)
   and the suggestions with a "via SSO" label (commit 8), with Sol reviews. The back-channel commit waits for the provider's logout-token shape
   (LT-121, question 8).
4. **Summary email** (LT-126; user 2026-12-18: "Add an option for a daily summary email", then
   "configurable if so boards or only specific ones etc"): plan approved (Opus, three rounds),
   build in its 9 commits with Sonnet reviews; access at send time gets a Sol review.

Dropped: **Linked Trello boards** (user, 2026-12-17: "won't do").

## Later

Nothing parked; new ideas go on the board (ToDo or Backlog).
