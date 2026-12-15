-- +goose Up
ALTER TABLE users
    ADD COLUMN must_change_password boolean NOT NULL DEFAULT false,
    ADD COLUMN deactivated boolean NOT NULL DEFAULT false,
    ADD COLUMN last_login_at timestamptz;

-- +goose Down
ALTER TABLE users DROP COLUMN last_login_at, DROP COLUMN deactivated, DROP COLUMN must_change_password;
