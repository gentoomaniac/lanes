-- +goose Up
-- Single-use tokens of the "forgot password" mail. Only the hash is stored, like sessions. A user
-- has at most one: issuing a new token deletes the old one.
CREATE TABLE password_resets (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL UNIQUE REFERENCES users ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE password_resets;
