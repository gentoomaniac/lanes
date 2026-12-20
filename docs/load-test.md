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
5. **Work per stream and event.** A notification reaching a stream costs two statements for each
   receiver (the frame, 1.2 ms, and the unread count, 2.5 ms, which also calls
   `board_access_level` for every unread notification); a chat event costs a channel access check
   (0.6 to 1 ms); a board event a role check. 20,000 notifications and 20,000 chat events were
   delivered in 11 minutes. Fine at this size, but it is what grows with watchers times
   activity.
6. **Whole board in one answer.** `GET /api/boards/{id}` takes about 210 ms for a board with 300 to
   400 cards, whatever the load (paging or lazy lists would help a very large board).

## What the test does not show

- One run of 11 minutes: no long-term effects (table growth, autovacuum, cache warming).
- A database in RAM with the default Postgres settings; a disk would add write latency.
- People act every 3 to 10 seconds, with a fixed mix I chose; only the shape of Lanes' own
  routes is real. Nobody uploads or downloads files, creates boards, logs in or changes settings.
- The load generators ran on the same host as the servers.
- Cards have synthetic text from a small vocabulary, which makes search results large.
