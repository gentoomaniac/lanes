-- +goose Up
ALTER TABLE users ADD COLUMN last_active_at timestamptz;
UPDATE users SET last_active_at = last_login_at;

-- +goose Down
ALTER TABLE users DROP COLUMN last_active_at;
