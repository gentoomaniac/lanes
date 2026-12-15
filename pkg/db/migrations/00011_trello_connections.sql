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

-- +goose Down
DROP TABLE trello_connections;
