# Load test

Lanes is built for up to about a thousand users, a few hundred of them active at once, on one
server process and one PostgreSQL (see "Scale target" in [design.md](design.md)). The load test
checks that, finds where the instance starts to slow down and shows what gives out first.

## Running it

```
make loadtest
```

It needs podman, Go and Node, and pulls the images `docker.io/grafana/k6:1.5.0` and
`docker.io/library/postgres:17`. A run takes about 12 minutes, 11 of them under load. It
never touches the running app: it uses its own pod (`lanes-load-<pid>-<time>`) with random free
localhost ports, no volume of the app and not the Postgres on port 5432, and it removes the pod
and the image it built at the end, also when it fails. Run one at a time, and not while the host
is busy: the script waits while the 1-minute load average is above 8 (`LOAD_AVERAGE_MAX`).

What `loadtest/run.sh` does:

1. Builds the server image from the working tree and starts a pod with Postgres (with
   `pg_stat_statements`) and the server, each with CPU and memory limits.
2. Migrates and seeds the database (`loadtest/seed`, 15 seconds).
3. Runs the k6 scenario (`loadtest/k6/scenario.js`) in a container inside the pod (since run 2 it
   talks to the server over the pod's localhost, not the published port), and next to it
   `loadtest/sse`, which holds the live event streams.
4. Samples CPU, memory, the connection pool and Postgres every 10 seconds (`loadtest/sample.mjs`).
5. Collects the slowest statements from `pg_stat_statements` and writes `report.md`
   (`loadtest/report.mjs`).

The results (raw data and `report.md`) go to `~/.cache/trello-work/load-test/<run>/`, where the
script prints the path. They include `users.json` with the session secrets and API tokens of the
seeded people; they are made at random for every run and never reach the repository.

Settings, as environment variables: `LOAD_STAGES` (the ramp, below), `SERVER_CPUS` (4),
`SERVER_MEMORY` (2g), `POSTGRES_CPUS` (4), `POSTGRES_MEMORY` (3g), `LOAD_AVERAGE_MAX` (8) and
`RESULTS_DIR`. A short smoke run to try a change of the scripts:
`LOAD_STAGES=10s:20,25s:20,5s:0 make loadtest`.

## The data

The seeder fills the tables with COPY, as the API would have left them: boards get their chat
channel and slug from the database's own functions, access comes from team ownership, board members
and the "instance" visibility, so the access filtering of the queries is really used. The shape is
the same for every run (seed 1); only the credentials are random.

| What | How many |
|------|----------|
| People (with a session each; every tenth also an API token) | 1,000 |
| Teams (8 to 16 people each) | 83 |
| Boards (40% personal, 60% owned by a team, 3% visible to everyone) | 3,000 |
| Board members (guests, a quarter of them viewers) | 7,364 |
| Lists, labels | 11,924, 18,000 |
| Cards (80% of the boards have 3 to 15, 15% have 20 to 60, 5% have 150 to 400) | 84,228 |
| Comments, checklists, checklist items | 100,575, 15,230, 61,066 |
| Attachment rows (the files do not exist; nobody downloads them) | 3,398 |
| Activity rows, chat messages | 84,228, 64,321 |
| Watches, notifications | 95,558, about 14,000 |

The database is about 230 MB after seeding.

## The scenario

Person n of the 1,000 is virtual user n. The number of people rises in steps, with a hold at each
level to measure:

```
30s:100,60s:100,30s:200,60s:200,30s:300,120s:300,30s:400,60s:400,30s:500,60s:500,30s:600,90s:600,30s:0
```

(300 is the scale target and holds for two minutes; 400 to 600 look for the knee.)

- **People in the web app** (90%): send the session cookie, like a browser. The first thing is what the
  app loads on start (`/api/me`, boards, unread count, chat channels, the first board). After that
  every 3 to 10 seconds one action (agents every 2 to 8): open a board (18%), open a card (28%), move a card (8%),
  comment (7%), read chat (7%), post to chat (5%), search (8%), look at notifications (5%),
  change a card (4%), make a card (3%), check a checklist item (2%), "my cards" (3%), "my
  activity" (2%). Somebody who may only read a board only reads.
- **Agents** (10%, the people with an API token): the same pace, but every action is an MCP tool
  call on `/mcp` with the token (`get_board`, `get_card`, `search_cards`, `add_comment`,
  `move_card`, `post_chat_message`, `list_notifications`, `list_boards`).
- **Event streams**: every person holds two streams like a browser tab (`/api/me/events?overview=boards` and
  `/api/me/events?board=<id>`), so 600 people hold 1,200 streams. They are opened by
  `loadtest/sse`, which k6 cannot do. Every 4 seconds it also posts a chat message as one person and
  times how long it takes to reach the stream of another one in the same channel.

The routes in the tables are named by a short key:

| Key | Request |
|-----|---------|
| `me`, `boards`, `unread`, `channels` | `GET /api/me`, `/api/boards`, `/api/notifications/unread-count`, `/api/chat/channels` (once per person, at app start) |
| `board`, `card`, `comments` | `GET /api/boards/{id}`, `/api/cards/{id}`, `/api/cards/{id}/comments` |
| `move`, `comment`, `card.patch`, `card.create`, `item.toggle` | `POST /api/cards/{id}/move`, `POST /api/cards/{id}/comments`, `PATCH /api/cards/{id}`, `POST /api/lists/{id}/cards`, `PATCH /api/checklist-items/{id}` |
| `chat.list`, `chat.post` | `GET`, `POST /api/chat/channels/{id}/messages` |
| `search`, `notifications`, `my.cards`, `my.activity` | `GET /api/search`, `/api/notifications`, `/api/me/cards`, `/api/me/activity` |
| `mcp.<tool>` | `POST /mcp`, `tools/call` of that tool |

The server is called directly. The real setup has nginx in front, which adds a little.

## The machine

A shared development host: 24 cores, 32 GB RAM, Linux 6.18, podman 6.1.4, Postgres 17.12, k6
1.5.0. Other containers ran on it (the load average was 1.2 before the run and 1.6 to 3.1 during
it), and k6 and the stream client ran on the same host. Limits per container: server 4 CPUs
and 2 GB, Postgres 4 CPUs and 3 GB (its data directory is in RAM, as in the other tests, so disk
speed is not part of the result), k6 6 CPUs. Postgres has its default settings (128 MB
`shared_buffers`) with `pg_stat_statements.track=all`.

## Results

One run, 03:09 to 03:21 (local time) on 2026-12-20. 39,441 requests in all, 0.01% failed (see "Errors"), p50 4.3 ms,
p95 153 ms, p99 309 ms, slowest 2.1 s.

### Per level

| People | Requests/s | Failed % | Server CPU mean / max | Postgres CPU mean / max | Pool in use max | Pool waits (seconds waited) | Streams |
|--------|-----------|----------|----------------------|-------------------------|-----------------|------------|---------|
| 100 | 16.5 | 0.00 | 2 / 3 % | 43 / 112 % | 2 of 24 | 0 (0 s) | 200 |
| 200 | 32.9 | 0.00 | 4 / 4 % | 72 / 135 % | 4 of 24 | 1 (0 s) | 400 |
| 300 | 49.2 | 0.10 | 6 / 6 % | 114 / 159 % | 3 of 24 | 2 (0 s) | 600 |
| 400 | 66.0 | 0.08 | 7 / 8 % | 158 / 193 % | 3 of 24 | 6 (0 s) | 800 |
| 500 | 82.2 | 0.04 | 10 / 11 % | 209 / 262 % | 4 of 24 | 49 (0 s) | 1,000 |
| 600 | 98.7 | 0.05 | 13 / 14 % | 258 / 313 % | 21 of 24 | 4,600 (139 s) | 1,200 |

CPU is in percent of one core, so the limit of 4 CPUs is 400 % for the server and for Postgres.
"Failed %" is, per route, the larger of the failed HTTP requests and the failed MCP tool calls
(a tool that fails answers 200), weighted by the requests; that is why it is higher than the 0.01%
of failed HTTP requests above. Pool waits are counted over the hold of a level. Memory of the server at
600 people: 156 MB, 3,066 goroutines. Postgres: 26 connections at most. The load average of the
host stayed between 1.2 and 3.1.

### Latency per route in ms (p50 / p95 / p99)

| Route | 100 | 300 | 500 | 600 |
|-------|-----|-----|-----|-----|
| board | 4.7 / 12 / 216 | 4.6 / 14 / 214 | 4.5 / 210 / 216 | 4.6 / 212 / 890 |
| card | 3.1 / 4.9 / 6.1 | 3.0 / 4.0 / 5.6 | 3.0 / 4.6 / 9.0 | 3.1 / 19 / 872 |
| comments | 1.4 / 1.8 / 2.3 | 1.4 / 2.0 / 3.0 | 1.4 / 2.2 / 3.1 | 1.5 / 2.7 / 97 |
| move | 5.1 / 6.9 / 8.6 | 5.0 / 6.2 / 7.1 | 4.9 / 7.1 / 9.1 | 5.1 / 29 / 536 |
| comment | 4.9 / 5.9 / 6.7 | 4.4 / 6.1 / 7.8 | 4.4 / 6.1 / 8.4 | 4.5 / 30 / 314 |
| chat.list | 2.7 / 4.1 / 5.1 | 2.5 / 4.3 / 212 | 2.4 / 3.6 / 211 | 2.5 / 22 / 337 |
| chat.post | 4.7 / 5.5 / 6.2 | 4.1 / 5.6 / 7.1 | 4.1 / 6.1 / 8.3 | 4.2 / 20 / 195 |
| search | 80 / 95 / 286 | 138 / 154 / 226 | 140 / 178 / 345 | 145 / 445 / 1140 |
| notifications | 8.2 / 9.7 / 12 | 2.6 / 10 / 209 | 2.9 / 9.3 / 212 | 3.4 / 113 / 215 |
| card.patch | 4.7 / 6.9 / 7.0 | 4.4 / 6.0 / 8.2 | 4.5 / 6.5 / 15 | 4.6 / 29 / 282 |
| card.create | 8.8 / 10 / 10 | 7.5 / 9.5 / 10 | 7.6 / 11 / 12 | 7.5 / 28 / 507 |
| item.toggle | 5.6 / 5.9 / 6.0 | 3.1 / 5.6 / 5.7 | 2.8 / 4.9 / 4.9 | 3.3 / 6.7 / 25 |
| my.cards | 73 / 77 / 78 | 75 / 274 / 285 | 75 / 284 / 287 | 77 / 288 / 696 |
| my.activity | 233 / 425 / 445 | 205 / 413 / 448 | 209 / 424 / 472 | 250 / 655 / 1,962 |
| mcp.list_boards | 45 / 45 / 45 | 45 / 180 / 251 | 45 / 51 / 52 | 47 / 479 / 945 |
| mcp.get_board | 4.6 / 211 / 212 | 4.3 / 208 / 212 | 3.8 / 19 / 212 | 4.1 / 210 / 505 |
| mcp.get_card | 7.8 / 15 / 15 | 7.1 / 11 / 14 | 6.8 / 13 / 27 | 7.1 / 22 / 298 |
| mcp.search_cards | 82 / 86 / 86 | 138 / 151 / 157 | 141 / 172 / 183 | 145 / 477 / 1,586 |
| mcp.add_comment | 4.7 / 5.5 / 6.1 | 4.4 / 6.1 / 7.5 | 4.6 / 5.9 / 11 | 4.6 / 16 / 629 |
| mcp.move_card | 10 / 17 / 17 | 10 / 17 / 18 | 10 / 19 / 32 | 11 / 82 / 2,018 |
| mcp.post_chat_message | 51 / 54 / 54 | 52 / 57 / 62 | 53 / 62 / 88 | 54 / 155 / 360 |
| mcp.list_notifications | 7.0 / 8.5 / 8.8 | 3.5 / 12 / 143 | 3.6 / 9.8 / 149 | 3.9 / 84 / 557 |

The levels 200 and 400 are in the run's `report.md`. Read the table with care:

- `me`, `boards`, `unread` and `channels` are left out: each person calls them once, when the app
  starts, so a level has 0 or 1 samples of them. The database statistics below show what they cost
  over the whole run.
- `board` has two kinds of answers: 4 to 5 ms for a small board, and about 210 ms for the few boards
  with 300 or more cards (the 95th and 99th percentile are those). That does not change with load.
  *Second run:* the 210 ms most likely came from the network path of k6, not from the handler (see "Second run").
- The search words come from a list of 58 (the card titles use the same words), so every word is in about a fifth of the cards and a
  search finds about 19,000 cards before the access filter. Real searches are more selective; the
  search times are an upper bound.
- The agents' `mcp.get_board` is the same board read as `board`.

### Event streams

At 600 people there were 1,200 open streams, no stream dropped and none failed to open. Opening a
stream took 53 ms (p50), 102 ms (p95), 158 ms (p99). A chat message posted on one connection
reached another connection after 6.7 ms (p50), 9.7 ms (p95), 11.8 ms (p99), slowest 54 ms
(165 probes, none lost). Over the run the clients received 20,268 chat, 20,346 notification, 1,926 board and
5,436 overview events.

### Errors

Four requests failed in the web routes: `item.toggle` answered 403, because a person checked an
item of a card on a board where she may only read (the script remembers the last card across a
change of board). The agents got 1% to 3% tool errors on `add_comment`, `move_card` and
`post_chat_message`, which are the same refusals on boards where the agent may only read. Both
are mistakes of the scenario, not of the server; the server logged no error besides two
"context canceled" lines when the streams were closed at the end. Nothing timed out and no
request got a 429 or a 5xx.

### Slowest statements in Postgres

From `pg_stat_statements` over the whole run (with `track=all`, so the statements inside functions
count too). The queries are shortened.

| Total s | Calls | Mean ms | Max ms | Statement | Route |
|---------|-------|---------|--------|-----------|-------|
| 444 | 2,881 | 154 | 1,397 | card search: `FROM boards b JOIN cards c ... WHERE board_access_level(b.id, $1) >= ... AND (c.title ILIKE $2 OR c.description ILIKE $2)` | `search`, `mcp.search_cards` |
| 188 | 28,849 | 6.5 | 451 | channels of a user: `SELECT ... FROM chat_channels ch JOIN boards b ... WHERE board_access_level(b.id, $1) >= $6` | `channels`, stream start, every chat event of a stream |
| 188 | 25,543,342 | 0.007 | 55 | `board_access_level(board, user)` itself, called by the others | |
| 145 | 583 | 248 | 2,060 | `FROM activity a JOIN boards b ... WHERE a.user_id = $1 ...` | `my.activity` |
| 71 | 867 | 81 | 739 | the open cards of the user: `FROM cards c JOIN lists l JOIN boards b WHERE board_access_level(b.id, $1) >= $19` | `my.cards` |
| 62 | 1,327 | 47 | 304 | `SELECT b.id, b.title, ... FROM boards b WHERE NOT b.archived AND board_access_level(b.id, $1) >= $4` | `boards`, overview stream start |
| 53 | 20,886 | 2.5 | 94 | `SELECT count(*) FROM notifications n JOIN activity a ...` (unread count) | `unread`, every notification of a stream |
| 24 | 53,861 | 0.45 | 55 | the session lookup | every request |
| 24 | 20,348 | 1.2 | 57 | `SELECT n.id, a.kind ... FROM notifications n` (the notification frame) | every notification of a stream |

`EXPLAIN` of the same statements on the seeded data, without load: the channel list, the board
list and the board part of the search each take 43 to 45 ms because `boards` is read
completely (3,000 rows) and `board_access_level` is called for every one of them (48,000 buffer
hits per call). The activity statement reads all 84,000 `activity` rows, as there is no index on
`activity.user_id`, and joins them with all boards in a nested loop (280 ms).

## Where the knee is

Up to **500 people** at the same time (about 80 requests per second and 1,000 streams) every
route keeps its latency: the simple ones stay at 1 to 10 ms, and the p95 of every route stays below 300 ms
except `my.activity` (about 415 ms). At 300 people, the target, nothing is near a limit: the
server uses 6% of one core, Postgres 114% of one core (limit 400%), 3 of 24 database connections are in use.

At **600 people** it tips. In the second half of the hold there was one stall of about ten seconds:
all 24 connections of the pool were busy and about 4,050 requests for a connection had to wait
(138 seconds in total; the table counts 4,600 waits and 139 seconds for the whole hold, the rest
are spread over it). The p95 of most routes rose 3 to 10 times (`card` 4.6 to 19 ms, `comment` 6
to 30 ms, `move` 7 to 29 ms, `chat.list` 3.6 to 22 ms, `card.patch` 6.5 to 29 ms, `search` 178 to
445 ms, `mcp.move_card` 19 to 82 ms, `mcp.list_boards` 51 to 479 ms), and the p99 to 0.3 to 2 s. A few
routes hardly moved (`comments`, `item.toggle`, `mcp.get_card`, `board`). The
requests all finished (no timeouts, no errors), so the knee is about **500 to 600 people with
this behaviour**, 1.7 to 2 times the scale target. The scenario has each person do something
every 6.5 seconds on average, which is busier than most real "active" people, so the real
headroom is probably larger.

The server process is not the limit: at 600 people it used 13% of one core and 156 MB. Postgres
used 258% of one core (limit 400%) and its connection pool ran out. Two things make the real knee lower
or higher than here:

- The pool has 24 connections here because the host has 24 cores: `pgxpool` takes the larger of 4
  and the number of cores, and Lanes has no setting for it. On a 4 core machine the server gets 4
  connections and will stall much earlier.
  *After LT-143:* at least 10, and `pool_max_conns` in `DATABASE_URL` sets it.
- Everything else on the host shared the machine and nginx was not in the path, in either
  direction.

## Bottlenecks, worst first

1. **`board_access_level()` as a row filter.** The channel list, board list, search and "my
   cards" ask `WHERE board_access_level(b.id, user) >= n` of every board, a sequential scan of
   `boards` with one function call (several lookups) per row: 43 to 45 ms at 3,000 boards, growing
   in step with the number of boards, 25 million calls in the run. This is the "per-request scan
   of all boards" that the scale target rules out. The channel list is also run
   for each new stream and after a membership change. These statements used the most database time
   together. The overview query (`WITH owned, member, via_team`, 2.9 ms mean) finds the same
   boards from the other side; a function or view that lists the boards of a user that way, used by
   the others, would remove it.
2. **`GET /api/me/activity`.** 248 ms mean, 2 s at most, p95 413 to 655 ms in every level: a
   sequential scan of `activity` (no index on `user_id`) joined with all boards. It grows with
   the history, not with the load. Needs an index on `activity (user_id, created_at DESC, id DESC)`
   and a join that starts from the rows found.
   *After LT-142:* the index (migration 73) and a query that reads the user's rows in index
   order and joins them with `accessible_boards`: a page takes about 2 ms on the seeded
   database instead of 270 ms (numbers in the commit message).
3. **Search.** 154 ms mean, p99 1.1 to 1.6 s at 600 people. Part of it is the board filter of
   (1); the rest is the trigram scan of common words (an upper bound, see above).
4. **The size of the connection pool.** The one stall at 600 people. Not configurable and tied to
   the core count of the host, 4 on a small machine. A setting for the maximum (and a note in
   [configuration.md](configuration.md)) would let the operator size it against Postgres'
   `max_connections`. What exactly started the stall is not known: the server log was not kept in
   this run (it is now, as `server.log.gz`).
   *After LT-143:* at least 10 connections, and `pool_max_conns` in `DATABASE_URL` sets it.
5. **Work per stream and event.** A notification reaching a stream costs two statements for each
   receiver (the frame, 1.2 ms, and the unread count, 2.5 ms, which also calls
   `board_access_level` for every unread notification); a chat event costs a channel access check
   (0.6 to 1 ms); a board event a role check. 20,000 notifications and 20,000 chat events were
   delivered in 11 minutes. Fine at this size, but it is what grows with watchers times
   activity.
   *After LT-144:* most of the cost was the planning of the queries, not their work.
   `board_access_level` is a SQL function that Postgres plans again at every call site of every
   statement (about 1 ms, 0.04 ms to run), so the 60,000 direct role checks and every chat access
   check paid it. Migration 74 writes it in PL/pgSQL, which keeps its plan per connection (see
   "Permissions" in design.md): one role check 0.69 to 0.03 ms, a channel access check 1.2 to
   0.07 ms, the unread count of someone with 12 unread 1.6 to 0.4 ms. The session lookup of every
   request and ping also scanned all sessions (a `coalesce` hid the grace condition from the
   indexes); it is now a keyed lookup, 0.65 to 0.03 ms at a thousand sessions. Numbers from the
   seeded database, one connection, prepared statements; not measured under load.
6. **Whole board in one answer.** `GET /api/boards/{id}` was measured at about 210 ms for a board
   with 300 to 400 cards, whatever the load. *Second run:* that time most likely came from the
   network path of k6, not from the handler (see "Second run").

## Second run (2026-12-20)

The same scenario, seed and ramp to 600 people, 05:03 to 05:15 (11 min 37 s from start to
cleanup). The host was quiet: load average 0.54 before the run and 1.84 at most in the samples
(mean 0.4 to 1.0 per level). Run 1 had 1.2 before and 1.6 to 3.1 during.

**Numbers in brackets, and the columns marked run 1, are run 1.**

### What changed between the runs

- LT-147: `accessible_boards` (migration 72) for the board list, the channel list, my cards and search.
- LT-142: an index for "my activity" (migration 73).
- LT-143: the pool has at least 10 connections. It is 24 on this host in both runs.
- **The network path of k6.** In run 1 k6 ran with `--network host`. It reached the server
  through the published port, which rootless podman serves with pasta.
  Now k6 runs inside the pod and calls `127.0.0.1:8000`. Its requests skip the port proxy.
  The stream client (`loadtest/sse`) still uses the published port.
- The host load also differed (see above).
- `report.mjs` also shows k6's `http_req_waiting` (time to first byte) and
  `http_req_receiving` (delivery of the body).

So the runs differ in several things at once. Where a difference can be traced to one of them,
the text says how sure that is.

### Per level

| People | Requests/s | Failed % | Worst route p95 ms | Server CPU mean / max | Postgres CPU mean / max | Pool in use max (sampled) | Pool waits (seconds waited) |
|--------|-----------|----------|--------------------|-----------------------|-------------------------|---------------------------|-----------------------------|
| 100 | 16.1 | 0.00 (0.00) | 20 my.cards (425 my.activity) | 2 / 3 (2 / 3) | 11 / 16 (43 / 112) | 0 (2) | 0, 0 s (0, 0 s) |
| 200 | 32.8 | 0.10 (0.00) | 21 my.cards (417 my.activity) | 4 / 4 (4 / 4) | 20 / 24 (72 / 135) | 1 (4) | 2, 0 s (1, 0 s) |
| 300 | 49.5 | 0.05 (0.10) | 21 my.cards (413 my.activity) | 5 / 6 (6 / 6) | 32 / 38 (114 / 159) | 1 (3) | 0, 0 s (2, 0 s) |
| 400 | 66.6 | 0.05 (0.08) | 21 my.cards (415 my.activity) | 7 / 8 (7 / 8) | 47 / 51 (158 / 193) | 1 (3) | 21, 0 s (6, 0 s) |
| 500 | 83.9 | 0.04 (0.04) | 20 my.cards (424 my.activity) | 9 / 10 (10 / 11) | 62 / 67 (209 / 262) | 8 (4) | 10, 0 s (49, 0 s) |
| 600 | 98.7 | 0.09 (0.05) | 21 my.cards (655 my.activity) | 12 / 13 (13 / 14) | 85 / 90 (258 / 313) | 1 (21) | 228, 0.1 s (4,600, 139 s) |

CPU is in percent of one core (limit 400 %). The request rate is the same in both runs because
the scenario sets it. In all, 39,589 requests (39,441), 1 failed at HTTP level (4); p50 3.7 ms
(4.3), p95 8.6 ms (153), p99 17 ms (309), slowest 102 ms (2,091), a `search` at 600 people. At
600 people the server used 156 MB and 3,035 goroutines (156 MB, 3,066). Postgres had 26
connections at most in both runs, 12 of them active at most (24).

### Per route in ms (p50 / p95 / p99)

Only the routes that tell the story. The other routes sit at 1 to 10 ms in both runs, and the
p95 of all of them is in the run's `report.md`. The last two columns are k6's time to first byte
and delivery of the body at 600 people (p95).

| Route | Run 1 at 300 | Run 2 at 300 | Run 1 at 600 | Run 2 at 600 | Run 2 at 600: waiting p95 | receiving p95 |
|---|---|---|---|---|---|---|
| board | 4.6 / 14 / 214 | 4.2 / 7.1 / 11 | 4.6 / 212 / 890 | 4.2 / 7.6 / 11 | 7.6 | 0.1 |
| chat.list | 2.5 / 4.3 / 212 | 2.6 / 3.5 / 4.5 | 2.5 / 22 / 337 | 2.6 / 3.3 / 4.1 | 3.2 | 0.0 |
| search | 138 / 154 / 226 | 4.2 / 7.7 / 9.6 | 145 / 445 / 1140 | 4.2 / 7.3 / 9.5 | 7.3 | 0.0 |
| notifications | 2.6 / 10 / 209 | 2.6 / 9.2 / 11 | 3.4 / 113 / 215 | 3.0 / 8.5 / 16 | 8.5 | 0.1 |
| my.cards | 75 / 274 / 285 | 17 / 21 / 23 | 77 / 288 / 696 | 17 / 21 / 25 | 21 | 0.2 |
| my.activity | 205 / 413 / 448 | 2.7 / 3.7 / 4.6 | 250 / 655 / 1962 | 2.6 / 4.0 / 4.7 | 4.0 | 0.0 |
| mcp.get_board | 4.3 / 208 / 212 | 3.7 / 11 / 12 | 4.1 / 210 / 505 | 3.7 / 6.9 / 11 | 6.9 | 0.1 |

For every route and level with more than 5 requests, the p95 of the whole request is within
0.23 ms of the p95 of the time to first byte. The p95 of the delivery is 0.4 ms at most.

The failures are on the same routes as in run 1. They are `item.toggle` (one failed request at
600 people) and the agents' write tools `mcp.add_comment`, `mcp.move_card` and
`mcp.post_chat_message` (1 to 6 % tool errors). No 429, no 5xx, no timeout. The server log of
this run is empty (`server.log.gz`, 20 bytes), so it says nothing about the run.

### The large boards: run 1's claim

Run 1 said that `board` takes about 210 ms for a board with 300 or more cards, whatever the
load, and listed it as a bottleneck. Run 2 does not show it. With the same seed, `board` has
p99 11 ms at every level and 14.4 ms at most. At 600 people its p95 is 7.6 ms: time to first
byte 7.6 ms, delivery 0.1 ms.

The cause is most likely the network path of k6: in run 1 the answer of about 250 KB crossed
the pasta port proxy, now it does not. This is not measured on either path. Run 1 did not record
waiting and receiving, and the SQL fixes and the host load changed at the same time.

Two other facts point away from the handler:

- LT-145 profiled a 400-card board on this seed and found 10 to 13 ms in the server.
- Run 1's server histogram (`metrics-final.txt`) has a mean of 8.6 ms and 99.3 % of the requests
  under 50 ms. That excludes a slow handler for the p95 at most levels, but not firmly at 600
  people.

The old figure should not be used as a measure of Lanes. The real setup has nginx in front, with
a path of its own; this run says nothing about it.

### The pool at 600 people

In run 2 the pool counted 228 waits worth 0.1 s at 600 people. Run 1 had 4,600 waits worth
139 s. The counter is the better evidence: samples every 10 s cannot show a stall of about ten
seconds.

The samples agree. At most 1 of 24 connections was in use, and Postgres had 12 active
connections at most (24 in run 1, with 313 % CPU).

So no stall occurred in run 2. What started the stall of run 1 is still not known. Its server
log was not kept, and the log of run 2 is empty. The pool is now at least 10 connections and
`pool_max_conns` sets it (LT-143); on this host it is 24 either way.

### Streams

1,200 open streams at 600 people, none dropped, none failed to open (the same in run 1).
Opening one took 4.4 ms (p50), 7.7 ms (p95), 10.2 ms (p99); run 1: 53, 102, 158 ms.
A chat message reached another connection after 7.1 ms (p50), 8.7 ms (p95), 10.6 ms (p99),
slowest 41 ms; 164 probes, none lost (run 1: 6.7, 9.7, 11.8, 54 ms). The stream client still
crosses the pasta proxy. The faster opening fits the faster channel and board lists.

### Where the knee is now

Not reached. Up to 600 people (98.7 requests/s, 1,200 streams) the p95 of every route stays at
21 ms or below, and nothing grows with the level. The server used 12 % of one core and Postgres
85 % (limit 400 % each). Run 1 tipped at 500 to 600 people. The knee is above the tested range,
more than twice the scale target of 300. Finding it takes a ramp beyond 600.

The caveats of run 1 hold. The scenario is busier than most real people, and nginx is not in
the path. A small host has a pool of 10 connections now, not 4.

### Slowest statements in Postgres, and what remains

From `pg_stat_statements` over the whole run. The nine add up to about 200 s of database time in
11 minutes, spread over up to 12 connections. The sixth is part of the others. Nothing limits at
this load; the order is by database time.

| Total s | Calls | Mean ms | Max ms | Statement |
|---------|-------|---------|--------|-----------|
| 42.4 | 20,362 | 2.08 | 14 | unread count, `SELECT count(*) FROM notifications n JOIN activity a ...` (stream, per notification) |
| 34.2 | 60,006 | 0.57 | 2 | `SELECT board_access_level($1, $2)`, called by handlers |
| 33.3 | 26,445 | 1.26 | 4 | channels of a user (stream start and chat events) |
| 22.9 | 54,082 | 0.42 | 3 | the session lookup, on every request |
| 21.1 | 19,822 | 1.07 | 5 | the notification frame (stream) |
| 17.6 | 1,917,482 | 0.01 | 2 | `board_access_level` itself, inside other statements (run 1: 25.5 million calls) |
| 15.6 | 5,995 | 2.61 | 8 | the overview query of a user (`WITH owned, member, via_team`) |
| 11.8 | 927 | 12.76 | 24 | my cards, the highest mean of all statements; about 390 rows per call |
| 8.1 | 2,902 | 2.79 | 100 | card search via `accessible_boards` (run 1: 154 ms mean) |

What remains, worst first:

1. **Work per stream and event** (rows 1, 3 and 5). It grows with watchers times activity. 20,000
   notifications and 20,000 chat events were delivered.
2. **Access checks per request** (rows 2, 4 and 6). Each call is cheap (0.01 to 0.6 ms); the
   sum is what counts.
3. **`GET /api/me/cards`** (row 8). The slowest route of the web scenario (p50 17 ms, p95 21 ms
   in k6), and far from a problem.
4. **Search** (row 9). Only worth a look if real searches cost more than these.

The pool is no longer on the list: run 2 used 1 of 24 connections, and a small host now gets 10
and can tune it. The whole board in one answer is not a bottleneck either; see above.

## What the test does not show

- One run of 11 minutes: no long-term effects (table growth, autovacuum, cache warming).
- A database in RAM with the default Postgres settings; a disk would add write latency.
- People act every 3 to 10 seconds, with a fixed mix I chose; only the shape of Lanes' own
  routes is real. Nobody uploads or downloads files, creates boards, logs in or changes settings.
- The load generators ran on the same host as the servers.
- Cards have synthetic text from a small vocabulary, which makes search results large.
