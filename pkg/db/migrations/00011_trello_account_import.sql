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
-- A job that was running when the server stopped is marked failed at the next start.
CREATE TABLE trello_imports (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    status      text NOT NULL CHECK (status IN ('running', 'done', 'failed')),
    boards      jsonb NOT NULL,
    cards_done  integer NOT NULL DEFAULT 0,
    files_done  integer NOT NULL DEFAULT 0,
    error       text NOT NULL DEFAULT '',
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
-- At most one running import per user.
CREATE UNIQUE INDEX trello_imports_one_running_idx ON trello_imports (user_id) WHERE status = 'running';
CREATE INDEX trello_imports_user_idx ON trello_imports (user_id, started_at DESC);

-- +goose Down
DROP TABLE trello_imports;
DROP TABLE trello_connect_states;
DROP TABLE trello_objects;
DROP TABLE trello_connections;
