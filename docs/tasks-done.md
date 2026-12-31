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
4. **Archive, search and filters** (2026-12-15). Archived items view, global card search,
   board filter by label/member/due. Also the gaps found while building the frontend: delete
   for good for archived lists, a list of archived boards to restore, board members say whether
   they are explicit or come from the team, and the list rename rolls back when the PATCH fails.
5. **CI and compose** (2026-12-15). GitHub Actions tests on every push and releases on `v*`
   tags (goreleaser binaries, multi-arch ghcr images), docker-compose.yml, configurable nginx
   upstream; see docs/ci.md.
6. **Repo presentation** (2026-12-15). Logo, wordmark, banner, social preview, README with
   status and screenshots, docs/brand.md.
7. **Chat** (2026-12-15). Side panel with team and board channels (members only), history,
   threads, `#card` and `@person` references resolved per reader, unread and mention counts,
   live events; see "Chat" in docs/design.md.
8. **Registration modes** (2026-12-15). Server settings page for instance admins with the
   registration mode (open, invite-only, admin-created; `REGISTRATION_MODE`, old
   `REGISTRATION_OPEN=false` kept as alias), invite links (expiry, uses, team invites,
   revocation), admin user management (create, reset password with forced change, deactivate),
   revocation that closes live streams; see "Registration modes" in docs/design.md.
9. **Attachments** (2026-12-15). Pluggable storage with files on disk in a bind-mounted host
   directory (`ATTACHMENTS_DIR`, `MAX_UPLOAD_MB`), upload with server-side type sniffing,
   image previews, card covers, board background photos, safe downloads (sandbox CSP,
   attachment disposition), streamed uploads through nginx, board-lock serialisation of
   uploads and deletes; see "Attachments" in docs/design.md.
10. **Trello importer** (2026-12-15). "Import from Trello" in the Create menu: upload a board
    JSON export, preview with counts and warnings, map Trello members to Lanes users, import
    into a personal or team board in one transaction. Hardened against crafted exports (size,
    nesting and per-type budgets, text caps, batched member matching). Follow-ups: attachment
    file download with a Trello API key, card references as "relates to" links; see "Trello
    import" in docs/design.md.
11. **Card dependencies** (2026-12-15). Jira-like card links with editable link types (global
    ones in the "Link types" tab of /admin, board-specific ones in board settings), blocks /
    is blocked by as one type seen from both ends, relates to, parent / sub-task, Done list
    flag, Blocked and link-count badges, blocked/blocking filters, cycle check with a budget,
    hidden-card placeholders; see "Card links" in docs/design.md.
12. **Go module path** (2026-12-15). `github.com/gentoomaniac/trello` renamed to
    `github.com/gentoomaniac/lanes`; with it, `make check` runs the CI's pinned gofumpt, which
    had been failing CI since the chat merge.
13. **Live update connections** (2026-12-15). One stream per tab, `GET /api/me/events?board=`,
    replacing the board and chat streams; hidden and back/forward-cached pages close it and
    resync when shown; caps per user, address and process, write deadlines, board-indexed
    fanout. Lifts the stall with three tabs open; HTTP/2 with TLS lifts the remaining
    one-connection-per-tab limit.
14. **Hidden blockers show Blocked** (2026-12-15, user decision). A card blocked by (or
    blocking) a card the viewer cannot read shows Blocked (or blocking); the placeholder still
    hides everything else.
15. **SMTP email and upload limit** (2026-12-15). SMTP settings in the admin panel (host, port,
   TLS mode, sender, test mail), invite links by mail, forgot password and admin reset links
   (hashed single-use tokens, per-IP and per-account limits); the upload limit (default 25 MB)
   is a server setting. Reviewed by Sonnet and three GPT 6.1 Sol rounds.
16. **Admin boards panel** (2026-12-15). Boards tab in Server settings: list with search and
   filters, join (recorded), archive, visibility, move to team, transfer owner, delete; every
   access-granting change is recorded in the activity table; `GET /api/admin/teams`. Reviewed by
   Sonnet and three GPT 6.1 Sol rounds (audit gaps, stale admin checks, user lock order).
17. **Team names on starred boards** (2026-12-15). Starred team boards show "(team name)".
18. **Activity log and notifications** (2026-12-15). Activity rows for notifying changes, fan-out
   to watchers who can read the object, bell with unread count and live updates, watch toggles
   on boards, lists and cards, auto-watch settings, @mention notifications, due-soon reminders,
   90-day cleanup. Reviewed by Sonnet and three GPT 6.1 Sol rounds (watch races, job batching
   and lock order, A-B-A reminders).
19. **In-app dialogs** (2026-12-15). Every browser confirm replaced by a shared in-app dialog
   (`useConfirm`): specific titles and labels, red for destructive actions, type the title to
   delete a board, focus trap, Escape and Enter; e2e fails on any native dialog.
20. **User filter in the admin Boards tab** (2026-12-15). Pick a user (combobox over all accounts)
   and an owner/member relation; Team and Owner columns. Reviewed by Sonnet and GPT 6.1 Sol.
21. **Trello account import** (2026-12-15). Connect a Trello account (admin API key + authorize
   page with a single-use state, or pasted key and token), pick boards and targets, one member
   mapping, background import with progress, queue, cancel and limits; attachment files
   downloaded from Trello hosts only (public addresses, byte budgets); Trello ids kept in
   `trello_objects` for a later mirror. Reviewed by Sonnet and four GPT 6.1 Sol rounds. Not
   built: cross-board "relates to" links.
22. **API tokens and API docs** (2026-12-15). Personal access tokens (`Bearer lanes_...`, hashed,
   expiry, revocation that closes open streams, 600/min, 50 per user, never admin rights, no
   cookie fallback) managed in the profile; `/api/openapi.json` generated from Go route
   descriptors and types, with tests that keep it complete. Reviewed by Sonnet and three GPT 6.1
   Sol rounds.
23. **Trello token help** (2026-12-15). The import page explains how to get a key and token
   ("Get a token"), and shows Trello's reason when it refuses them.
24. **MCP server** (2026-12-15). `lanes mcp` (stdio, talks to a Lanes URL with a token) and `/mcp`
   (streamable HTTP, in-process through the API with the caller's token), 21 tools for boards,
   lists, cards, labels, comments, checklists, links, chat and notifications; search by board;
   limits and timeouts; docs/mcp.md. Reviewed by Sonnet and two GPT 6.1 Sol rounds. Gaps: no
   card moves across boards, no board descriptions.
25. **Board ownership and access** (2026-12-15). Boards have an owner (account or team) and a
   creator; editor and viewer roles; visibility members, instance or world (logged-out read
   access by link); teams as board members; one SQL access function; owner-only options shown
   read-only to members. Access is rechecked under the board lock on every change, with a
   documented lock order and retries on deadlocks. Migration 00014 (reversible). Reviewed by
   Opus twice and five GPT 6.1 Sol rounds.
26. **User avatars** (2026-12-15). Upload in the profile (PNG, JPEG, GIF, WebP; re-encoded to a
   256 px square PNG, metadata dropped), served with nosniff, CSP and ETag revalidation; initials
   as fallback; admins can remove one; overlapping avatar stacks. Bounded decoding (2 slots,
   upload deadline), per-user rate limit, rechecks in the transaction. Migration 00015. Reviewed
   by Sonnet and three GPT 6.1 Sol rounds.
27. **Board header on phones** (2026-12-15). The member row hides when it only shows you, and
   on phones for logged-in people.
28. **Link previews** (2026-12-15). Cards whose title or description holds links show the page's
   title, picture and site, fetched by the server behind an SSRF guard (public addresses on ports
   80/443 only, checked at every dial and redirect, absolute deadlines, no compression, byte and
   pixel limits), re-hosted so browsers never contact the site, cached per board with expiry and
   an LRU storage cap; per-board and instance rate limits; admin switch. Migration 00016.
   Reviewed by Opus and three GPT 6.1 Sol rounds.
29. **Board photos** (2026-12-15). Trello imports bring the board's background photo (from
   Trello's and Unsplash's hosts, without credentials). Photos form a library of the board's
   owner, shown as tiles next to the colours: editors upload and pick, the account or the team's
   owners and admins delete (not while in use), 50 per owner, transfers take the photo along.
   Migration 00017. Reviewed by Sonnet and three GPT 6.1 Sol rounds.
30. **Board layout** (2026-12-15, after the user's Trello screenshot). Slim one-row board header
   with member avatars and "+N" opening a members popover, icon-only on phones; dark rounded
   lists with card counts; compact card badges; no overflow from long words; popovers and dialogs
   return focus to what opened them.
31. **Archive lane and panel** (2026-12-15). Archived items left the board settings; a board
   setting (off by default) shows a read-only "Archive" lane at the end of the board, and a
   searchable Archive side panel (Cards and Lists tabs, paged) opens from the lane or settings.
   Restore falls back to the first open list when the card's list is archived.
32. **Client address behind reverse proxies** (2026-12-15, the user's Traefik report).
   `TRUSTED_PROXIES` lists the proxies whose X-Forwarded-For entries count; nothing is trusted by
   default, the pod trusts its loopback nginx and compose its pinned nginx address. Rate limits
   now see each user's address behind Traefik.
33. **Visibility confirmation and sudo mode** (2026-12-15, the user's request). Every board
   visibility change asks first (title to widen, password to make public). A confirmed password
   opens a 10-minute sudo window on the session (rotated secret, 60 s grace without sudo) that
   guards making boards public, API tokens, transfers, team and instance admin grants, password
   resets by admins and the mail, public URL and registration settings; one per-account limit for
   password checks; team mutations recheck the actor's role under the team lock.
34. **Installable app with offline reading** (2026-12-15, the user's request). Web app manifest,
   icons, safe-area insets and a service worker: the app installs on Android (HTTPS needed),
   keeps the app shell, and, where offline saving is on (installed app by default, a profile
   switch), keeps the last state of boards and cards for reading offline with an "Offline" pill
   and edits turned off; cleared on logout (also offline), 401, user change, revocation or after
   30 days.
35. **Branding and branded mails** (2026-12-15, the user's request). Lanes' own identity: a
   slate-violet primary on cool grays (the user picked the grayer variant), self-hosted Inter, a
   refined mark and new art, auth pages with a lane motif, Trello-like defaults replaced, and
   HTML mails with a plain-text twin (`make mail-preview`).
36. **Colour themes** (2026-12-15, the user's request: "a Slack style theming engine"). Seven
   presets (Lanes, Violet, Olleet, Ocean, Forest, Ember, High contrast), custom themes with a
   contrast guard that refuses unreadable ones, sharing by theme string or preview link, stored
   per user, and an instance default for admins.
37. **Login throttling** (2026-12-16, found in the visibility review). Failed logins are
   limited per account (10) and per client address (30, IPv6 per /64) in 15 minutes, sign-ups to
   10 per address and hour, and bcrypt work to 4 slots (then 503). Unknown emails answer like
   wrong passwords (dummy compare, per-email lock against timing); a password reset lifts a
   lockout; throttle logs are capped. Reviewed by Sonnet and three GPT 6.1 Sol rounds.
38. **Faster API tests** (2026-12-16, architecture review; user: "No check should run that
   long"). The race suite went from ~17 min to ~30 s: a migrated template database cloned per
   test, the cheap bcrypt cost in test servers (one test keeps the real cost), background
   workers opt-in, `api.Options` instead of mutable globals, and `t.Parallel()` everywhere.
39. **Clean shutdown** (2026-12-16, architecture review). The server owns a registry of its
   background workers; on SIGINT/SIGTERM it stops accepting, cancels streams and jobs, waits up
   to 10 s for the HTTP drain and the workers, then closes PostgreSQL. Exit 0 when clean, 1 at
   the deadline with the unfinished jobs logged; interrupted Trello imports are marked failed.
40. **Version in the server settings** (2026-12-16, the user's request). Release images, `make
   images` and compose builds carry the version and commit; instance admins see "Lanes 0.2.0
   (commit abc1234)" in the General tab of the server settings (not in healthz). Also fixed the
   centred Link previews checkbox.
41. **Simplify for one process** (2026-12-16, architecture review, "Scale target"). The
   notification jobs run without a leader lock; Trello imports lose their owner, heartbeat and
   reaping. At startup an import still queued or running is failed with "The import was
   interrupted by a server restart. Start it again."; batching and the deadline stay.
42. **E2e start** (2026-12-16). `make e2e` takes its ports from the kernel, waits (bounded,
   with liveness checks and log tails on failure) until the API answers through the web
   server, and two runs from different worktrees no longer collide. The smoke test waits for
   the register form and excuses only late disconnect messages right after the offline step.
43. **User activity for admins** (2026-12-16, the user's request). Users carry `last_active_at`,
   written at most every 5 minutes per user on authenticated requests (session or API token).
   The admin Users tab shows it next to the last login, sorts by name, last login or last
   active, and filters "inactive for more than N days".
44. **Backup, restore and upgrades** (2026-12-16, architecture review). `make backup` writes the
   database dump and the file store with a manifest and checksums; `make restore` verifies it,
   stages files and loads a temporary database before swapping both, and leaves the old data
   intact on failure. `make up` backs up first (`SKIP_BACKUP=1` skips), also for a stopped pod
   with guards against a second Postgres on the volume. Uploads get 507 below
   `MIN_FREE_DISK_MB`; `lanes files [--delete]` finds orphan files; compose pins
   `LANES_VERSION`. See docs/operations.md.
45. **Architecture quick wins** (2026-12-16, architecture review). Board and chat events are
   sent inside the change's transaction; the web app drops board, card, thread and channel
   answers a newer request outdated; channel access checks no longer count unread messages;
   card comments and thread replies are paged; every API request is logged at Info with route
   pattern, status and duration (no paths, so no secrets); a short `smoke` browser job runs on
   pull requests.
46. **Reverse proxy / TLS** (2026-12-16, the user's request). The session cookie is Secure when
   `PUBLIC_URL` is https (or `COOKIE_SECURE`, or Lanes serves TLS); docs show nginx, Caddy and
   Traefik setups. `--tls-self-signed` serves HTTPS (and HTTP/2) with a certificate kept in the
   file store's reserved `tls/` directory, renewed before expiry or on a host change;
   `--tls-cert`/`--tls-key` take a real one.
47. **Flaky tests under load** (2026-12-16). Shutdown no longer waits 5 s for connections that
   never sent a request (a real server bug behind the shutdown test flake); the Trello import
   tests cancel only once the first board is under way; the smoke test waits for the state
   each step needs (dialog open, tab in front, mutation polling in background tabs).
48. **Server metrics** (2026-12-16, the user's request). `GET /metrics` in Prometheus format
   behind `METRICS_TOKEN` (404 without one): requests by route pattern, durations, in-flight,
   event streams, database pool, job runs, build info, instance counts and the Go runtime. The
   server settings get an Overview tab with users, boards, cards, storage, database size,
   uptime and version.
49. **Bot accounts** (2026-12-16, the user's request: "a separate user type"). Token-only users
   owned by a person or a team (team bots managed by team owners and admins), read or write
   scoped tokens, board and team membership through the normal add-member paths; never admin,
   owner or team admin (API checks plus database constraint and triggers). Disabling or
   retiring a bot ends its tokens at once, also for writes in flight (every write transaction
   rechecks the credential); retired bots keep what they wrote. Member lists show a fixed
   "Your bot / Your team's bot / Person's bot / Team bot" chip with the owner as far as the
   viewer may know it. Reviewed by Opus and GPT 6.1 Sol over four rounds.
50. **Browser notifications** (2026-12-16, the user's request: "browser notifications for chat
   and card updates"). Desktop notifications from the open app (no Web Push yet): off until
   switched on in the profile, then per kind (mentions, assignments, due dates, card updates,
   chat) and "only when the tab is hidden". One tab shows them, chosen with a Web Lock; the
   next tab takes over when it closes. Texts come from the server-filtered notification rows or
   an access-checked message fetch; clicking opens the card, board or chat. Needs HTTPS or
   localhost. Sonnet review approved.
51. **New card view** (2026-12-16, asked by the user after a screenshot of a mobile card view).
   The card dialog is one column with a compact header and a row of quick actions; comments and
   card changes share one activity section, newest first, paged with a time-and-id cursor that
   keeps working when the anchor is deleted. Changes are shown to editors and above only (until
   the board activity setting exists); "Comments only" hides them. The first page is kept for
   offline reading (plain URL only). Reviewed by Sonnet and GPT 6.1 Sol (three rounds).
52. **Per-user storage quota** (2026-12-16, the user's request). A server setting for upload
   storage per user in MiB (default unlimited) with per-user overrides in the admin Users tab
   (0 = unlimited). Attachments and board background photos count for their uploader, bots
   on their own row; avatars and link previews don't. Over the limit an upload gets a 403
   naming the limit and its file is removed; the check runs in the upload transaction with the
   uploader's row locked, so parallel uploads can't slip past. Usage shows in the profile and
   the Users tab. Sonnet review approved.
53. **Login throttling for real accounts** (2026-12-16, from a GPT 6.1 Sol review). Made-up
   emails could fill the capped per-account login limiter and leave real accounts unthrottled.
   A lookup before bcrypt now sends real accounts to their own limiter (no cap; only real
   accounts can create keys) and made-up emails to the capped one; both answer the same 429.
   Password change and sudo checks are uncapped too. The residual enumeration once 50,000
   made-up emails were sent is documented. Reviewed by Sonnet and GPT 6.1 Sol.
54. **Offline copies drop boards that lost access** (2026-12-16, the user's answer on offline
   reading: "Important is that there's no more updates"). `GET /api/me/board-access` tells the
   app which saved boards it may still open; the service worker checks when the app starts or
   comes back online and forgets the others (board, cards, links, activity, covers, background
   and attachment pictures), guarded against account switches. An open board's stream sends
   `access.revoked` and ends; every event is checked after its commit, so nothing written after
   the revocation reaches the device. Titles in other saved cards' links may stay. Reviewed by
   Sonnet and GPT 6.1 Sol (two rounds).
55. **Login via generic OIDC** (2026-12-16, the user's request; Google and GitHub follow).
   Authorization code with PKCE through go-oidc; identities keyed by issuer and subject; a new
   SSO user with a verified email gets an account per the registration mode (invite links pass
   through; never the first account); an existing account with a password is linked only from
   the profile after a password sign-in (open question with that default). Only a fresh
   provider sign-in opens sudo, also "Confirm with <provider>" for SSO-only admins. Settings in
   the admin "Single sign-on" tab or `OIDC_*` env (env wins, secret write-only). Reviewed by
   Opus (two rounds) and GPT 6.1 Sol (three rounds).
56. **Board activity view** (2026-12-16, the user's request: "the board owner can set what is
   shown to whom"). The owner switches the activity on or off for editors (default on), viewers
   and readers of public boards (default off); the owner always sees it. An Activity side panel
   in the board menu lists the changes, newest first, paged, filterable by card and live. The
   card feed, watcher change notifications and the archive's "archived by" follow the setting;
   comments, mentions and notifications about you don't. Not kept offline. Reviewed by Sonnet
   and GPT 6.1 Sol (two rounds).
57. **Settings pages with a sidebar** (2026-12-16, the user's screenshot of a settings sidebar).
   `/settings/...` replaces the profile dialog and the team page: Personal (Profile, Activity,
   Cards, Settings, Applications) and per team Boards, Members, Settings; a phone menu at narrow
   widths; old team links redirect. New `GET /api/me/activity` and `GET /api/me/cards` follow
   board access and the activity setting. Reviewed by Sonnet and GPT 6.1 Sol (endpoints).
58. **Instance audit log** (2026-12-16, the user's request: "an audit log so that you can see
   recent activity", with setting changes). `audit_log` rows in the action's transaction:
   logins and failures, logouts, sudo, sign-ups, passwords, tokens, bots, OIDC links, invites,
   admin actions and every server, board, team and account setting change with old and new
   value (secrets only as "changed"). Failed logins keep the account or "unknown email" and the
   client address, never typed text. Admin "Audit log" tab with filters and paging; retention
   365 days by default (changing it needs sudo), cleaned hourly in batches. Reviewed by Sonnet
   and GPT 6.1 Sol (four rounds).
59. **Login via Google and GitHub** (2026-12-16, the user's request of 2026-12-15, plus "quick
   guides on how to setup SSO with Google or GitHub" and a provider button row like a sign-up
   page). Google is OIDC with its fixed issuer; GitHub an OAuth2 adapter (state and PKCE, the
   numeric user id as subject, only a verified primary email links or creates an account; a
   GitHub login never opens sudo). One button per configured provider on the login and register
   pages; per-provider forms with setup guides in the Single sign-on tab. Provider errors are
   logged only as fixed reasons and allowlisted OAuth codes. Reviewed by Sonnet and GPT 6.1 Sol
   (two rounds).
60. **Ctrl+Enter saves** (2026-12-16, the user's card: "ctrl + enter to send/save"). Ctrl+Enter,
   or Cmd+Enter on macOS, saves the card description and new or edited comments and submits the
   team description and invite forms; plain Enter is unchanged and IME composition (Safari's
   keyCode 229 too) never submits. Reviewed by Haiku (two rounds).
61. **Calendar and table views** (2026-12-16, the user's card "Calendar and table views,
   workspace-wide views"). Every board has Board, Table and Calendar views (`?view=`, remembered
   per board); the calendar shows month or week, and editors drag a card to another day. A new
   Cards page (`/cards`, replacing Settings, Cards) shows the same views across the boards the
   user is a member of, by scope (all, personal, a team) and "only assigned to me", backed by
   `GET /api/me/cards`; the MCP server gains `list_due_cards`. Reviewed by Sonnet (two rounds)
   and GPT 6.1 Sol.
62. **Personal notifications** (2026-12-16, the user's card: "They list all the things that concern
   me ... everything that could be browser notifications or push notifications"). A notifications
   page (Settings, Notifications; "View all" in the bell) lists everything by day with filters and
   read marks. Chat messages now become notifications for readers who opted in (one switch with
   the desktop popup, off by default), so every desktop notification is in the list; reading a
   channel marks its entries read. Reviewed by Sonnet (three rounds) and GPT 6.1 Sol.
63. **Bot icons, shown with their owner** (2026-12-16, the user's card: "Personal bot accounts
   should show in the activities and assignment as the user with the bots icon ... in the Github
   style overlapping"). Bots get their own icon (uploaded by whoever manages the bot, or a
   generated robot), and every user summary carries a bot badge: a personal bot shows as its
   owner's avatar with the bot's icon overlapping, named "Bot (bot of Owner)", in activity,
   comments, members, chat, notifications and the admin list. Visitors never see the owner.
   Reviewed by Sonnet (two rounds) and GPT 6.1 Sol.
64. **Files in comments and pasted images** (2026-12-16, the user's cards). Files pasted or
   dropped into a card description are uploaded as card attachments and linked in the text.
   Comment boxes take pasted, dropped or picked files too; those belong to their comment, show
   under it and are deleted with it. A comment's files are drafts, visible only to their uploader,
   until the comment is saved; unclaimed drafts are removed after a day. Reviewed by Sonnet and
   GPT 6.1 Sol.
65. **Emoji reactions** (2026-12-16, the user's card "Emoticon reactions to cards and comments").
   Cards, comments and chat messages take emoji reactions from the full Unicode emoji list: a
   reaction bar under each with counts and who reacted, a picker with search, and a `react` tool in
   the MCP server. Reacting needs write access; only readers of the item see its reactions. Display
   names are now limited to 100 characters. Reviewed by Sonnet, GPT 6.1 Sol (three rounds) and
   Claude Opus (standing in for Sol's last round).
66. **Login hardening from the access audit** (2026-12-16, a GPT 6.1 Sol audit). Every write
   checks the browser session again inside its transaction, so a revoked session can't finish a
   slow request; logins to passwordless accounts spend the same bcrypt time as others; a password
   reset by mail also unlinks external logins and ends personal bot tokens and the account's invite
   links (default taken, see QUESTIONS.md). Lock order is users, then sessions, then teams and
   boards. Reviewed by Sonnet, GPT 6.1 Sol and Claude Opus (two rounds, standing in for Sol).
67. **Web hardening from the content and access audits** (2026-12-16, GPT 6.1 Sol audits).
   Markdown goes through an allowlist sanitizer (raw HTML isn't rendered, `data:` images are
   dropped), the app pages carry a content security policy and `Referrer-Policy: same-origin`
   (also on the copy the service worker serves offline), the access log leaves out query strings,
   referrers and invite tokens, link previews log the host only, and MCP calls carry the caller's
   real address. Reviewed by Sonnet and Claude Opus (standing in for Sol).
68. **One copy of three fixed things** (2026-12-16, GPT 6.1 Sol's history review: bugs fixed in one
   place lived on in copies). Link previews send their board event in the transaction of the
   preview row through the shared emitter, and a test refuses `pg_notify` outside the emitters
   and transactions; OIDC, Google and GitHub share one settings code path, so saving one provider
   no longer cancels the other providers' pending logins; fetch and uploads classify answers in
   one module, so only a real 401 logs you out and a failing `/me` is retried with backoff.
   Reviewed by Sonnet (two rounds) and Claude Opus (provider settings, standing in for Sol).
69. **Resource limits from the content audit** (2026-12-16, GPT 6.1 Sol audits). Titles are at
   most 512 characters and descriptions and comments 65,536; boards and cards have count budgets
   (5,000 open cards, 1,000 lists and labels, 50 labels and 100 members per card, ...) checked
   under the board lock, also when a card leaves an archived list; Trello file imports and
   previews are admitted before their body is read (one per user, 30 an hour); avatars decode
   through the shared hardened image pipeline (`pkg/safeimage`); request bodies have an absolute
   read deadline and logins count before reading theirs; anonymous avatar reads are rate limited;
   deactivating an account stops its Trello imports. Reviewed by Sonnet and Claude Opus (two
   rounds, standing in for Sol).
70. **Lock plans for every transaction** (2026-12-16, GPT 6.1 Sol's history review: lock order
   bugs kept coming back, and a board transfer could deadlock with an admin's user change). Each
   transaction names its user, team and board rows up front and locks them in one order (users,
   then the session, then teams, then boards); rows read before locking are checked under the
   lock and the plan is made again when they changed. A guard refuses a later lock clause on
   users, teams or boards. Reviewed by Sonnet and Claude Opus (two rounds each, Opus standing in
   for Sol).
71. **Smaller follow-ups from the reviews** (2026-12-16). Logged-out board views share four
   global slots (load and encode only; the answer is sent after the slot is free), `/mcp` bodies
   get a read deadline that really reaches the connection, and two e2e races are gone (the
   archive panel after a viewport switch, the workspace calendar's cards). Reviewed by Sonnet
   (two rounds) and Haiku.
72. **History follow-ups** (2026-12-16, GPT 6.1 Sol's history review). Every change answers with
   what it read inside its checked transaction (cards, teams, comments, checklists, links, board
   members and teams), and a test refuses answer loaders on the pool in change handlers; the web
   app applies only the newest answer per card and per chat message and clears old load errors;
   request ids are parsed into the database's spelling in one place; comment paging works when the
   anchor comment is deleted (`before` now needs `before_at`); archived cards show whether you
   watch them. Reviewed by Sonnet and Claude Opus (two rounds, standing in for Sol).
73. **Server-side duplication fixes** (2026-12-16, GPT 6.1 Sol's duplication review). Chat
   excerpts replace references in one pass from one grammar (a name that looked like a card
   reference was rewritten), the board member list and the admin member count share one list of
   membership sources, the OIDC, Google and GitHub settings share one client credential field, and
   the MCP test helper fails on answers that aren't JSON. Shared API/MCP test fixtures were left
   out as not worth the indirection. Reviewed by Sonnet.
74. **Web duplication fixes** (2026-12-16, GPT 6.1 Sol's duplication review). Channels and
   threads share one message history (a resync after missed events reloads the newest page;
   older pages no longer repeat), every member row and picker shows bots the same way, card and
   user search share one debounced search that drops stale answers, card, board and my activity
   share one feed controller (each failure is reported), one copy button works over plain HTTP,
   and the admin boards and audit log share one filtered cursor list. Reviewed by Sonnet (two
   rounds).
75. **Invite links in the Users tab** (2026-12-16, user: "Invites should be in the users section
   as they're sort of a user creation variant"). The server settings show the invite links next
   to "Create a user"; the separate Invites tab is gone. Reviewed by Haiku.
76. **Parse the last raw request ids** (2026-12-16, Opus review of the lock plan). The board
   create `owner_team_id` and the Trello imports' mapped user ids and team ids go through
   parseID where they enter (an upper-case mapped id used to drop the user silently), so the
   lock plan no longer lower-cases ids. Mentions stay a lower-case grammar shared with the web
   app. Reviewed by Opus (security, standing in for Sol).
77. **Card reactions on the board** (2026-12-16, user: "Make the emoticons for a card show in
   the board. And a little + to add one without opening the card"). Board tiles show the
   reactions as emoji and counts (no names, which stay in the card), editors toggle them and add
   one with a small "+" without opening the card; viewers see them read-only. Reviewed by Opus
   and Sonnet.

78. **Board and card templates** (2026-12-16, Lanes card). Owners mark a board as a template and
   new boards start from it (labels, open lists and cards with unchecked checklists; due dates
   on request); editors mark cards as templates and add copies from a list. Copies are gated
   per user, budgeted and hold the template only FOR SHARE (new shared board locks in the lock
   plan). Reviewed by Sonnet and Opus (security, standing in for Sol).

79. **Sol catch-up: colours, deactivation locks, raw HTML** (2026-12-16, GPT 6.1 Sol's combined
   catch-up review). Colour fields accept only a name or #rrggbb (board backgrounds a colour,
   gradient or photo), in the API and as CHECKs (migration 00039 rewrites invalid stored values,
   e.g. odd label colours become gray); deactivating a person locks their personal bots with the
   admins in id order; raw HTML in Markdown shows as text, also after inline code tags. Reviewed
   by Sonnet and Sol.

80. **Sol catch-up: login provider races** (2026-12-16, GPT 6.1 Sol's combined catch-up review).
   A login, link or re-authentication that waited at the provider is refused when the
   provider's settings (or the public address) changed meanwhile: the final transaction rechecks
   them under a per-provider lock that settings changes take first. Linking an external login
   holds the session until it commits, so a logout can't slip past it. Reviewed by Sonnet and
   Sol (three rounds).

81. **Chat files and typing indicators** (2026-12-16, Lanes card; reactions came earlier). Files
   and pasted images in chat messages and thread replies (drafts claimed by the message, the
   uploader's storage limit, download only for channel readers, deleted with the message, at
   most 10 per message, unsent drafts removed by the composer or swept after a day), and "Name
   is typing…" notices (no storage; per place and per person limits; only readers get them).
   Reviewed by Sonnet (two rounds) and Sol (three rounds).

82. **Sol catch-up 2: anonymous sends, chat badges, board answers** (2026-12-16, GPT 6.1 Sol's
   second catch-up review). The anonymous board gate holds its slot until the view is sent and
   closes a connection whose send outlives 30 s or fails; connections that accept no byte for
   30 s are closed beneath TLS (slow but progressing downloads are served); chat badges load on
   the transaction's connection (a guard catches nested pool reads); board change answers are
   read in their transaction. Reviewed by Sonnet and Sol (five rounds).

83. **Login page after logout** (2026-12-16, user report). After logging out, the login page showed no Google, GitHub or SSO buttons (and no "Forgot password?") until a reload: it read the public login info while the logout was still pending, and both the app and the service worker refuse everything then. That one public read now passes, without the session cookie (the worker fetches the canonical address itself), and the page reads it again when the connection returns. Reviewed by Sonnet (two rounds) and GPT 6.1 Sol (two rounds).

84. **Sign out everywhere** (2026-12-16, user ask on the password-reset decision card). A profile button for the breach case ends every session of the user and revokes their API tokens, their personal bots' tokens, their invite links and open password-reset links, after a password confirmation; unlinking Google, GitHub and SSO is an optional checkbox. Other tabs drop to the login page; a notice mail goes out (at most three per hour). Pending provider links and re-authentications are now bound to the session they started in (migration 00041), so none finishes after that session ended. Reviewed by Sonnet (two rounds) and GPT 6.1 Sol (two rounds).

85. **Bugs from the code-quality review** (2026-12-16). Card links default to outward when no direction is given (as documented); link preview texts are cut at a character boundary; /cards opens offline; list_due_cards skips cards without a due date; a guard test makes sure every file key column is known to `lanes files`; the board settings effect lists its dependency; the due filter is re-evaluated every minute. Reviewed by Sonnet.

86. **Stall test margin** (2026-12-16). The slow-but-progressing reader test failed once on a PR run under the race detector; its stall bound is 1.5 s instead of 300 ms now. Reviewed by Haiku.

87. **Migration round trip** (2026-12-16, code-quality review, safety nets). A test applies every migration, rolls each back and applies it again, and requires the exact schema of the version below and above after each step. It found three broken Downs (00002 left pg_trgm, 00010 failed and left indexes and a nullable column, 00022 re-added a default); fixed in the Down sections only. Lossy Downs say so ("Lossy:"). Reviewed by Sonnet.

88. **Frontend lint** (2026-12-16, code-quality review, safety nets). oxlint with the correctness and React hooks rules runs in `make check` and CI (ESLint can't parse TypeScript 7 yet; question in QUESTIONS.md). Its findings are fixed: five missing effect dependencies, one hook-like name, one unused variable; one intended omission is disabled with its reason. Reviewed by Sonnet.

89. **Named activity kinds, event types and notification reasons** (2026-12-16, code-quality review, safety nets). Activity kinds, live event types and notification reasons are typed constants in pkg/api instead of bare strings (same strings on the wire and in the database); tests refuse a bare spelling in pkg/api and compare the strings the web app checks with the Go constants. No mismatch was found. Reviewed by Sonnet.

90. **Plan: card numbers and board slugs** (2026-12-16, user idea). Planned in docs/design.md and queued after the refactorings; the plan was reviewed by Sonnet and Opus (two rounds each) against the code: slugs only resolve for members, references only through the completion, stored excerpts keep "a card", numbering of copies and imports.

91. **Shared helpers in the backend** (2026-12-16, code-quality review, area 2). One LIKE escaper; ids and limits through parseID/pageLimit; one scan list for user queries; one "end all access" helper for password reset and sign out everywhere; one identity insert; Postgres error codes, the deactivated/password/session-cookie reads and the Trello download budget shared; dead code and misplaced comments fixed; every server setting defined once (secret or plain explicitly), with defaults read from the definition and a snapshot test pinning the settings API and audit entries. Behaviour-neutral. Reviewed by Sonnet (two rounds) and GPT 6.1 Sol.

92. **README for 0.5** (2026-12-16, user ask). The feature list covers what 0.5 has (reactions, table and calendar views, chat files, Google/GitHub/OIDC login, bots, sign out everywhere, audit log, backups, metrics); What's next names the clean-ups and card numbers (0.6.0); screenshots retaken. Reviewed by Haiku.

93. **Web hooks and component splits** (2026-12-16, code-quality review area 3). `useAction` + `FormError` replace the hand-rolled busy/error handling in 32 files, `useLoad` (newest answer wins) the load effects of the settings, admin and board pages, `useRefreshOnEvent` the two debounced refresh blocks; `patchBoard` in the board context; BoardSettings split into one file per section, CardQuickActions/CardMeta out of CardModal; the board context split into data, display and panels; CSS duplicates removed. Reviewed by Sonnet (approved, four small points folded in).

94. **Test infrastructure** (2026-12-16, code-quality review area 2b). One `newEnv(t, opts...)` with options instead of five constructors, cheap password cost by default (three tests keep the production cost); shared createBoard/createList/createCard, one `waitFor`/`waitForState` that prints what it last saw, typed JSON accessors that name the key, `settle(t, why)` for "nothing happens" waits; `_internal_test.go` naming and clearer file names for the two Trello imports. `make test` 14.4 s → about 10 s. Reviewed by Sonnet (two small points fixed).

95. **Settings pages in one layout; floating user search** (2026-12-16, user asks). Personal, server and board settings share one shell (sidebar, close button, phone menu): server settings at /admin/<page>, board settings as pages at /b/<board>/settings/<page> instead of the dialog. The user search is a floating combobox with arrow keys, Enter and Escape (the card link search floats too); adding a member asks for the person first, then the role, default viewer. Reviewed by Sonnet.

96. **Board stops updating live after a server restart** (2026-12-16, user report). A stream the server refused (a 502 during a restart) made the client drop the board from its stream for good; it now retries with growing pauses (2 s … 30 s) and takes the board back, shows "Reconnecting…" meanwhile, and the chat and notification streams recover the same way. Unit test with a fake EventSource, e2e step. Reviewed by Sonnet.

97. **Board themes and the board options** (2026-12-16, user ask). Board editors give a board its own colour theme (board settings → Appearance), worn while the board is open; Settings has two independent options, "Use board themes" and "Show board backgrounds". Migration 00042, activity entry board_theme_changed, live through board.updated. Reviewed by Sonnet.

98. **Archive button on the board** (2026-12-16, user ask). A round button in the board's lower right corner opens the archive panel, hidden while a side panel is open. Reviewed by Haiku.

99. **Split long handlers and mixed files** (2026-12-17, code-quality review area 5). patchUser, deleteTeam, createBoard, patchCard and login split into steps; oidc.go, link_previews.go, events.go and auth.go split by concern (profile endpoints in profile.go); behaviour, messages and lock plans unchanged. Reviewed by Sonnet and Sol.

100. **Split the e2e suite** (2026-12-17, code-quality review area 4). smoke.mjs split into 14 step modules (81 steps) with a runner, `needs` between steps and `E2E_STEPS` filtering; one helper module for smoke, ci-smoke and readme-shots; expected errors scoped to the step that causes them; 67 sleeps replaced by waits for the result (e2e about 15% faster). Reviewed by Sonnet.

101. **Recently viewed boards** (2026-12-17, user ask). The home page shows the last five boards you opened under the starred ones, only boards you can still read; visits are kept per user (at most 20, written at most once a minute). Migration 00043. Reviewed by Sonnet and Sol.

102. **Link previews: remove, placeholders, options and admin clean-ups** (2026-12-17, user ask). An × removes a card's preview (picture deleted unless another card of the board shows it, fetch dropped; "Show previews" undoes it); placeholders with an × while writing the description; board option "Link previews" (hidden at once, deleted in the background) and user option "Show link previews"; server setting for the largest stored preview picture and admin clean-ups (unused, all pictures, whole cache) with sudo and audit entries. Preview pictures never count toward user quotas. Migration 00044. Reviewed by Sonnet and Sol.

103. **Storage page, file placeholders and the image overlay** (2026-12-17, user ask). Settings → Storage lists your uploads with size, place and date; select and delete, or clean up older than 30/90/365 days or a date (batches of 200, board photos in use skipped). Every file delete leaves a "Deleted file/image" placeholder (at most 20 per card, comment or message) and frees the quota; files in places you can no longer read are listed without names of the place and stay deletable. Images open in an overlay. Migration 00045. Reviewed by Sonnet and Sol.

104. **Avatar upload deadline per server** (2026-12-17, CI race). The race test found a parallel test changing the package-level avatar upload deadline while other tests uploaded; the deadline is now a per-server limit. No change in behaviour.

105. **Card numbers and board slugs** (2026-12-17, user ask, part of 0.6.0). Every board has a short name (suggested from the title, renamed by the owner, old ones kept as aliases); cards are numbered per board (LT-42, never reused); `#` picks a card in descriptions, comments and chat, shown as #LT-42 or "#hidden card"; search, routes and MCP take LT-42. Lookups by short name or number only for members. Migration 00046. Reviewed by Sonnet and Sol.

106. **Follow-ups from the refactoring reviews** (2026-12-17, review leftovers). One reset-link parser in the tests; sizes print with one function (5.0 KB); opening the board settings closes the archive and activity panels; the megabyte forms of the server settings line up; UserSearch builds its excluded set once; design.md no longer calls the metrics section planned, lists no storage-quota risk and names who sees the danger zone. Left out: the API test churn (raw assertions, repeated setup, hand-built paths) and UserFilter on useListSelection.

107. **Flaky e2e steps and the races behind them** (2026-12-17, merge runs). App: the notification list drops superseded reads and stale "Load more" answers; your own reaction answer is dropped when a newer refetch began after it (chat, threads, card dialog, comments; `mark()` on the request guards; card tiles stay a known gap). e2e: reconnect waits for online (cause unproven), card-numbers waits for the picker frame, board-themes for the board page.

108. **List automation and card markers** (2026-12-17, user ask; 0.7.0). One rule per list, run when a card is added to it (created there or moved in): move or copy, labels, members, due date, complete, archive, emoji marker. Runs with the rights of the person who saved it, checked at run time; archived and template cards do not trigger; no chaining; bots cannot save rules; copies count against the copy limit. Card markers show on the front, in the card dialog and in Linked cards. Migrations 00047, 00048. Plan reviewed by Opus, code by Sonnet and Sol.

109. **Reaction answers on card tiles and after a chat resync** (2026-12-17, e2e failure). The answer to your own reaction change is dropped when a newer board refetch or chat history refresh began after it; the reactions e2e step names the wait that timed out. Left open: a chat history refresh begun before the send and answered after the per-message refetch (narrow).

110. **List automation and chat polish** (2026-12-17, review leftovers). The rule dialog keeps unsaved edits when the rule changes underneath and shows a hint; the row pickers carry numbered labels; a chat history page no longer overwrites a message refetched on its own after the page began. Queued: messages arriving during a history load can still be dropped (pre-existing).

111. **Chat messages during a history load** (2026-12-17, review finding). Messages that arrive while a history page loads (events or your own send) are kept after the page; messages refetched after the page began replace its copy, also during the first load. e2e step `chat-history-race`.

112. **lanes-web version in the settings** (2026-12-17, user request). The web image carries its version and commit; General and Overview show server and web app builds and warn when they differ.

113. **List clean-up after N days** (2026-12-17, LT-107). Archives cards that have been in a list for N days; hourly sweep as the setter, no watcher notices, confirm before archiving at once. Migrations 00052, 00053.

114. **Team-owned automation** (2026-12-17, LT-107/LT-109). Rules and clean-ups on team boards belong to the team, run without a person, act on their own board only; paused ones stay paused at the switch (needs_review). Migrations 00054, 00055.

115. **Mail copies of notifications** (2026-12-17, LT-115). Confirmed address only, a delayed digest of unread notifications, one-click unsubscribe; access rechecked at send. Migrations 00059, 00060.

116. **Link preview requested during its fetch** (2026-12-17, LT-120). Reruns after the fetch instead of being dropped; fixes a flaky test.

117. **Plan: SSO single logout and group claims** (2026-12-17, LT-113). Approved by Opus after four rounds; build next.

118. **Plan: MCP resources, prompts and token scopes** (2026-12-17, LT-111). Approved by Opus after two rounds; build next.

119. **Plan: live board overview and cards page** (2026-12-17, LT-123). Approved by Opus after two rounds; build next.

120. **Board setting: show card covers** (2026-12-18, LT-130). Hides cover images and colours on a board without deleting them. Migration 00063.

121. **Plan: summary email** (2026-12-18, LT-126). Approved by Opus after three rounds; build next.

122. **Cards page: filters, new table, Standard or Compact** (2026-12-18, LT-125). Hides done cards by default; filters by text, labels and scope; sorts on the server. A cleaner table with the board and its owner, two lines per card on a phone. A personal "Cards table" setting brings back the dense table as Compact. All colours come from the theme. Migration 00064.

123. **Admin rights from OIDC groups, and group suggestions** (2026-12-18, LT-113 commits 7 and 8). The groups claim can make people instance admins. A group-given admin may run the instance but not change sign-in, mail, mappings or other admins, nor widen board visibility; the right ends with the group or another issuer. The team mapping suggests the admin's own groups and marks group-given memberships "via SSO". Migrations 00065 and 00066.

124. **Card context menu** (2026-12-18, LT-132). A right click on a card of the board (or the menu key, Shift+F10) opens a menu: assign members, add labels, link to card, move to list, archive. Only for board editors and not on archived cards; the request code is shared with the card dialog.

125. **Plan: account security** (2026-12-18, LT-127, LT-128, LT-129). "Account security (planned)" in docs/design.md: sessions (list, end one or all others), two-step verification (TOTP, recovery codes, fresh factor for admin identity routes, first session inside the registration transaction) and the personal data export. Reviewed by Opus (five rounds) and Sol (four).

126. **Live board overview and cards page** (2026-12-18, LT-123). The home page, the team boards page and the cards page follow an overview topic on the event stream and reload, throttled, when a board is gained, lost or changed. Hints go out as one audience notification; a stream knows at most 10,000 boards, each candidate path is cut at the cap before deduplication, loads have a 5 s deadline and 4 slots per server. Reviewed by Sonnet and Sol (seven rounds).

127. **Summary email** (2026-12-18, LT-126). A daily or weekly summary mail per user: their due and assigned cards, cards that changed, and unread notifications, for all boards or picked ones, at a chosen hour and zone, with a one-click unsubscribe. Access is checked again in a fresh transaction right before the send (account, address, choices, every card and notification); builds have a 30 s deadline and 10 s statements; sections stop at 50. Migrations 00067 and 00068. Reviewed by Sonnet and Sol (four rounds).

128. **Sessions: manage your devices** (2026-12-18, LT-129). A Security page in the personal settings lists each signed-in device (browser, method, IP, last used) and ends one or all others (sudo). An ended session is refused at once and its event streams close, logout included; a stream is admitted only after a strict recheck. Sign-up creates its first session in the registration transaction. last_used_at is written at most every 5 minutes with SKIP LOCKED, and an hourly sweep removes expired sessions. Push subscriptions belong to the session that made them. Migration 00069. Reviewed by Sonnet and Sol (three rounds).

129. **Default agent behaviour on boards** (2026-12-18, LT-134, the user's text). The MCP server instructions tell every agent how to work on a board unless the person says otherwise or the board's setup conflicts: read the board first, set up an empty board (ToDo, Questions, Doing, Done marked done, Won't do), follow live events or poll, take cards into Doing as a member, comment progress (not what the board already shows), ask through Questions, finish in Done or Won't do. Member arguments accept "me"; create_list and rename_list take `done`. A test keeps the tool names in the text real.

130. **Personal data export** (2026-12-18, LT-127). The Security page downloads one JSON file of what Lanes stores about the person: account, settings, sessions, tokens (no secrets), their comments, chat messages and notifications in places they can still read, and the audit entries about them. Never another person's private data, and no board contents. Sudo, session login and CSRF only; one at a time per person, 3 per hour, 2 at a time on the server. Row and byte caps, a 60 s budget, a write deadline backed by the connection watchdog (HTTP/2), nosniff. Start and end are audited. Guard tests catch new user columns, user references and audit kinds. No migration. Reviewed by Sonnet and Sol (two rounds).

131. **Two-step verification** (2026-12-18, LT-128; the last part of account security). An optional authenticator-app second step for password logins. Setup needs sudo and a confirmed address (while mail is set up); it shows a QR code and ten one-time recovery codes. Turning it on ends the other sessions and replaces the current one's secret. Turning it off or making new codes needs sudo and a current code. Sessions from before enrolment cannot mint tokens or link a provider; admin changes (making an admin, a local admin's password, reactivation, sign-in and mail settings, group mappings) need a fresh code. A local admin can reset it for a locked-out person (sudo, audited, mailed). The login step uses a SameSite=Strict challenge cookie, a replay guard, per-challenge, per-account, per-address and daily limits, and a flood-limited refusal audit; Google, GitHub and OIDC logins never ask. Secrets are sealed with AEAD bound to the user. The mail copies' confirmation became the shared address confirmation (`POST /api/me/email/confirmation`, old route kept as an alias for one release). Migrations 00070 and 00071. Built in two parts (PR #142 and this one), each reviewed by Sonnet and Sol (two rounds each).

132. **Activity: personal and bots views** (2026-12-18, LT-136). Settings → Activity has a Personal | Bots switch. Bots lists the changes of the bots I manage (my own, and team bots where I am owner or admin), with a filter of checkboxes, all selected by default and kept in the URL. `GET /api/me/activity?of=bots&bot=…` and `GET /api/me/bots`; the board access filter is applied for the viewer, a bot I don't manage is 404, and every item names its actor. No migration. Reviewed by Sonnet and Sol.

133. **MCP live updates** (2026-12-18, LT-133). Agents hear about changes instead of polling: subscribe to a board, a card or `lanes://notifications` and get `resources/updated`. Over stdio (`lanes mcp`, any protocol version) and over HTTP at `/mcp/live` (stateless, MCP 2026-07-28 and later only, `subscriptions/listen`; nginx `location = /mcp/live` without buffering); `/mcp` is unchanged, pinned by a golden test. Tokens are rechecked every 60 s (a 401 or two uncertain checks end everything), writes are bounded at 10 s, updates come only after the listen's acknowledgement, shared URIs are owned per listen, and listens are capped at 30 per token, 60 per user and 400 per server (429), on top of 8 token-opened event streams per user. No migration. Built in two parts (PR #143 and this one); reviewed by Sonnet, and by Sol over five rounds for part 2.

134. **List automation over MCP** (2026-12-20, LT-135). Agents can read and change a list's automation rules (`list_automations`, `add_automation`, `update_automation`, `order_automations`, `delete_automation`; targets by id or by list title, label name or member, "me" too), its clean-up after N days (`get_list_cleanup`, `set_list_cleanup`, `remove_list_cleanup`, `preview_list_cleanup`) and watch a list (`watch_list`). The tools call the existing API, so the rights stay: editors only, bots may only remove. The server instructions say to set rules only when the person asks, as they outlive the session. No migration. Reviewed by Sonnet.

135. **Test flake: CloseIdleConnections called** (2026-12-20, LT-138). The API and MCP tests, the OIDC and GitHub fetches and the MCP client sent their requests through `http.DefaultTransport`, whose idle connections every parallel test's `httptest.Server.Close` closes; that could fail another test's request mid-dial. The tests now use a transport of their own (`plainClient`), and the OIDC fetches and the MCP client each have their own connection pool with the same settings. Reviewed by Sonnet.

136. **Load test** (2026-12-20, LT-137). `make loadtest` starts a throwaway pod (Postgres 17 with pg_stat_statements and the server built from the tree, random localhost ports, removed on exit), seeds 1,000 users, 3,000 boards, 84k cards and 100k comments, and runs k6 (pinned) plus a Go client that holds two event streams per person: a ramp from 100 to 600 active people, 90% web, 10% MCP agents, about 12 minutes. First run in docs/load-test.md: at the target of 300 people the server used 6% of one core, p50 4 ms, p95 under 300 ms except my activity; the knee is between 500 and 600 people (one 10 s pool stall, nothing failed); 1,200 streams held, chat delivered in 7 ms. Postgres is the limit; bottlenecks are cards LT-142 to LT-147. No application code changed. Reviewed by Sonnet (two rounds).

137. **Board lists from the user's side** (2026-12-20, LT-147, from the load test). `accessible_boards(user, min_level)` (migration 00072) finds a user's boards and levels from the owned boards, the user's teams, the memberships, the member teams and the instance/world visibility, instead of asking `board_access_level` of every board. Board lists and my cards (`isMemberOfBoard`), the chat channel list and card search use it; single-board checks keep `board_access_level`. An equivalence test compares the two for every user and level. At 3,000 boards: board list 44 → 1 ms, my cards 81 → 5 ms, channel list 59 → 1 ms, search 115 → 12 ms. Reviewed by Sonnet and Sol.

138. **Database pool of at least 10 connections** (2026-12-20, LT-143, from the load test). pgx sized the pool by the CPUs (at least 4), so on a small box one slow query held up every other request. Without `pool_max_conns` in `DATABASE_URL` (URL or key=value form) the pool now holds at least 10 connections, one per CPU on bigger machines; `pool_max_conns` sets any other maximum. No migration. Reviewed by Haiku (two rounds).

139. **My activity from an index** (2026-12-20, LT-142, from the load test). `GET /api/me/activity` scanned all activity rows and asked `board_access_level` per row. Migration 00073 adds an index on `activity (user_id, created_at DESC, id DESC)`, and the query joins the viewer's `accessible_boards` with the same per-level activity settings (`activityLevelShownSQL`, shared with `activityShownSQL`). Same rows, order and pages; a test pages past a lost board without gaps or repeats. Typical user 280 → 2 ms, the bots view 9.5 s → 2 ms. Reviewed by Sonnet and Sol.

140. **Second load test run** (2026-12-20, after LT-147, LT-142 and LT-143). The harness reports k6's waiting and receiving time per route and runs k6 inside the throwaway pod, past the rootless port proxy. With the same seed and ramp: no knee up to 600 people, p95 8.6 ms (153), p99 17 ms (309), Postgres 85% of one core at 600 people (258%), no pool stall (228 waits, 0.1 s, against 4,600 and 139 s). Big boards are 8 ms at p95; run 1's ~210 ms was most likely k6's network path, not the handler (LT-145). The remaining costs are work per stream and event (LT-144), access checks and my cards. docs/load-test.md has both runs. Reviewed by Sonnet (two rounds).

141. **Deterministic e2e waits** (2026-12-20, LT-122). Seven e2e steps flaked under host load because they clicked or measured an element while it re-rendered (automation, drag-edge-scroll, two-factor, saved-boards-lost, board-ownership, visibility, reactions). A helper `clickWhenStable(selector, {timeout, target})` (puppeteer locator: attached, visible, enabled, still; the selector in the error) replaces those clicks. drag-edge-scroll reads the card's box through a locator, and the board settings and visibility clicks get a named 5 s timeout inside their retry loops. The chat part of the reactions step removes the reaction one user after the other; an API test of concurrent removal is a follow-up card. Three e2e runs passed. Reviewed by Sonnet.

142. **Less database work per live event** (2026-12-20, LT-144, from the load test). `board_access_level` had a UNION and an aggregate, so Postgres re-planned its SQL body at every call (about 0.7 ms of planning for 0.04 ms of work); migration 00074 writes the same body in PL/pgSQL, which keeps its plan per connection: a call 0.69 → 0.03 ms, a chat channel check 1.22 → 0.07 ms, an unread count 1.59 → 0.42 ms, a notification frame about 1.2 → 0.1 ms. A remaining scan of all boards with it as a row filter is about 18% slower; the hot listings use `accessible_boards`. The session lookup (`secretMatchesRow`) no longer scans all sessions on every request and stream ping (0.65 → 0.03 ms). Same access rules; tests cover access lost behind a stream's back for chat and notification frames. Reviewed by Sonnet and Sol (two rounds).

143. **A test for removing the same reaction at once** (2026-12-20, LT-148, from LT-122). Two people who both reacted, and one person in two tabs, remove the same reaction on a card and on a chat message while the test holds the item's row lock, so both removals really overlap: both answer 200, neither shows the remover's own reaction, nothing is left. Reviewed by Haiku (two rounds).

144. **MCP: watch, board settings, readable rules** (2026-12-20, LT-140 and LT-141). New tools `watch_board`, `watch_card`, `star_board`, `update_board` with `visibility`, `add_board_member`, `set_board_member_role` and `remove_board_member`, over the existing API routes, so the rights stay the API's. The server instructions say to change visibility and members only when the person asks, never `world` on the agent's own idea. Members are resolved by exact id first; a name or email that fits several members is refused, for the card and automation tools too. Automation rules name their target list and label when the board is given. Backgrounds, covers, themes, ownership transfer, team sharing, archive and delete are left out. Reviewed by Sonnet (two rounds).

145. **Board slugs and card numbers in the address** (LT-149): members see `/b/LT` and `/b/LT/42`, UUID links switch to that form, `/LT-42` opens a card; readers and logged-out visitors keep the UUID routes, and Copy link on world and instance boards stays on the id.

146. **Move cards between boards** (LT-150): a card moves to another board and takes its next number (LT-149 becomes SL-123); the old reference keeps resolving through `card_number_aliases` for readers of the card's new board only; labels are mapped by name, members, watchers and board-local links without a place on the target are dropped and listed in the history; the source board's log shows only that the card left. Card reads run in one snapshot, and notifications are redacted per recipient. Web "Move to board", `POST /api/cards/{id}/move-board`, MCP `move_card` with `board`.

147. **Trim the LT-150 plan out of the design** (LT-152): "Moving cards between boards" in docs/design.md keeps the decisions, data model and concurrency rules (about 90 lines instead of 750).

148. **Board log** (LT-151): board settings get a "Log" page (`GET /api/boards/{id}/log`, MCP `get_board_log`) listing lists created, changed and deleted, people and teams added, removed or given another role, board settings and labels, cards created or deleted and cards moved in from or out to other boards. It follows the activity switches, member-only rows never reach non-members, and the new kinds notify nobody.

149. **Sweep test flake** (LT-154): the list clean-up sweep tests give only the deliberately blocked board a short budget (2 s) and every other board 30 s, so a slow runner no longer fails them; the sweep itself is unchanged.
