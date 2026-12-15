-- +goose Up
-- Until when the session counts as having just confirmed its password ("sudo mode", see
-- docs/design.md): sensitive actions need it, a successful password check sets it.
ALTER TABLE sessions ADD COLUMN sudo_until timestamptz;

-- Entering sudo mode replaces the session secret. The previous secret stays valid for a short
-- grace for plain requests that were already on their way (never as sudo), and logs out the
-- session like the current one.
ALTER TABLE sessions ADD COLUMN prev_secret_hash bytea, ADD COLUMN prev_valid_until timestamptz;
CREATE INDEX sessions_prev_secret_hash_idx ON sessions (prev_secret_hash) WHERE prev_secret_hash IS NOT NULL;

-- +goose Down
DROP INDEX sessions_prev_secret_hash_idx;
ALTER TABLE sessions DROP COLUMN prev_secret_hash, DROP COLUMN prev_valid_until;
ALTER TABLE sessions DROP COLUMN sudo_until;
