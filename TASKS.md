# Tasks

Open queue, in order. New tasks go at the end unless the user says otherwise. Finished tasks
move to [docs/tasks-done.md](docs/tasks-done.md).

1. **Board ownership and access** (user, 2026-12-15). Owner (account or team) and creator per
   board; people and teams as members, all members equal; only the owner deletes, changes
   visibility and transfers; visibility members | instance ("Public") | world (with link,
   without login), replacing public boards and board roles. Covers the earlier "external
   boards" and "team admins manage all team boards" tasks. See "Board ownership and access" in
   docs/design.md. Board roles become editor | viewer (observer renamed, user 2026-12-15).
   Board settings show owner-only options read-only to the other members (user 2026-12-15).
   After
   notifications and the admin boards panel merge (both build on the
   current roles and get adapted here).
2. **User avatars** (user, 2026-12-15: "Members should be able to set avatars"). Upload in the
   profile (PNG, JPEG, GIF, WebP; re-encoded to a 256 px square PNG), served with safe headers,
   initials as fallback, admins can remove one. In progress.
3. **Trello background photos** (user, 2026-12-15: "I didn't have attachments but photo
   backgrounds"). Imports download the board photo (scaled, from Trello's hosts) and set it as the
   board background instead of the nearest gradient; failure falls back with a warning. In
   progress.
4. **Link previews** (user, 2026-12-15: "links showed previews in trello which would be nice to
   have"). Server-side fetch of og/twitter metadata and image behind an SSRF guard, cached and
   re-hosted, shown on card fronts and in the card modal; admin switch. In progress; needs a GPT
   6.1 Sol review (SSRF).
5. **Archive lane and panel** (user, 2026-12-15: "archived items shouldn't show in the board
   settings. Make it a special swim lane that is by default hidden but can be made visible in the
   board settings"; "make it a board setting"; "Users can also open the archive with a search as
   a side panel" like Trello's activity panel). A read-only last column "Archive" with archived
   cards and lists (open, restore, delete for good), shown when the board setting is on (default
   off); a searchable Archive side panel from the board menu (tabs Cards / Lists); the archived
   section leaves the board settings. After board ownership (it rewrites the board settings).

## Later

- **Linked Trello boards** (user idea, 2026-12-15): mirror Trello boards one way, later two-way
  sync; see "Linked Trello boards" in docs/design.md. Conflicts: user-chosen merge behaviour,
  default an error naming the conflicting Trello change. After the Trello account import.
- Calendar and table views, workspace-wide views
- Board and card templates
- Personal inbox, automation rules
- Chat reactions, chat attachments, typing indicators (user wants them, 2026-12-15)
