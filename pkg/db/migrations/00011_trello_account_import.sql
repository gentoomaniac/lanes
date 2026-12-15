-- +goose Up
-- The Trello credentials of a person who is importing their account (docs/design.md, "Account
-- import from Trello"). At most one per user and short-lived: they are deleted on disconnect,
-- when an import ends and once expires_at has passed. `credentials` is the API key and token as
-- JSON, encrypted with AES-GCM under a key kept in server_settings; it never leaves the server.
CREATE TABLE trello_connections (
    user_id         uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    credentials     bytea NOT NULL,
    trello_username text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);

-- The value that a browser carries through Trello's authorize page and back, so that a token in
-- /import/trello/connect#token=... cannot be pushed onto somebody else's session. Single use.
CREATE TABLE trello_connect_states (
    user_id    uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    state      text NOT NULL,
    expires_at timestamptz NOT NULL
);

-- Which Trello object a Lanes object was imported from, written by every Trello import (file or
-- account). It marks boards as imported already and lets a later sync update instead of
-- duplicating. lanes_id is not a foreign key: it points into a table chosen by kind, and the
-- rows go with the board.
CREATE TABLE trello_objects (
    board_id  uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    kind      text NOT NULL CHECK (kind IN ('board', 'list', 'card', 'label', 'checklist', 'comment')),
    trello_id text NOT NULL,
    lanes_id  uuid NOT NULL,
    PRIMARY KEY (board_id, kind, trello_id)
);
CREATE INDEX trello_objects_lanes_id_idx ON trello_objects (lanes_id);
-- "Was this Trello board imported already?"
CREATE INDEX trello_objects_board_kind_idx ON trello_objects (trello_id) WHERE kind = 'board';

-- One row per account import: the background job's progress. `boards` holds a JSON list with the
-- state of every chosen board (pending, running, done or failed, the new board, warnings, errors).
-- Jobs wait in `queued` until one of the server's few workers is free. `owner` names the server
-- process that runs the job and `heartbeat_at` is refreshed by it every 30 seconds: a job whose
-- heartbeat is older than two minutes is failed by any server (its process is gone).
-- `staged_keys` are stored attachment files that no board has taken over yet; whoever fails the
-- job deletes them. `bytes_downloaded` counts every byte read from Trello, for the download
-- budgets.
CREATE TABLE trello_imports (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    status           text NOT NULL CHECK (status IN ('queued', 'running', 'done', 'done_with_errors', 'failed', 'cancelled')),
    boards           jsonb NOT NULL,
    cards_done       integer NOT NULL DEFAULT 0,
    files_done       integer NOT NULL DEFAULT 0,
    bytes_downloaded bigint NOT NULL DEFAULT 0,
    error            text NOT NULL DEFAULT '',
    cancel_requested boolean NOT NULL DEFAULT false,
    staged_keys      text[] NOT NULL DEFAULT '{}',
    owner            text NOT NULL,
    heartbeat_at     timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);
-- At most one waiting or running import per user.
CREATE UNIQUE INDEX trello_imports_one_active_idx ON trello_imports (user_id) WHERE status IN ('queued', 'running');
CREATE INDEX trello_imports_user_idx ON trello_imports (user_id, started_at DESC);
CREATE INDEX trello_imports_started_idx ON trello_imports (started_at);

-- Bytes of attachment files that the imports of one (UTC) day may still read from Trello are
-- reserved here before the download, atomically, so the day's budget holds for imports that run
-- at the same time.
CREATE TABLE trello_download_budget (
    day  date PRIMARY KEY,
    used bigint NOT NULL
);

-- +goose Down
DROP TABLE trello_download_budget;
DROP TABLE trello_imports;
DROP TABLE trello_connect_states;
DROP TABLE trello_objects;
DROP TABLE trello_connections;
