-- +goose Up
-- Lanes runs as one server process, so a Trello import needs no owner and no heartbeat: at start
-- the server fails every import that is still queued or running, as the restart interrupted it.
ALTER TABLE trello_imports DROP COLUMN owner, DROP COLUMN heartbeat_at;

-- +goose Down
ALTER TABLE trello_imports
    ADD COLUMN owner text NOT NULL DEFAULT '',
    ADD COLUMN heartbeat_at timestamptz NOT NULL DEFAULT now();
-- The empty default only fills the existing rows; the original column has none.
ALTER TABLE trello_imports ALTER COLUMN owner DROP DEFAULT;
