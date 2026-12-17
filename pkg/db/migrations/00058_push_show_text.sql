-- +goose Up
-- Whether the push notifications of the user carry the text of the notification, or only "You have
-- a new notification" (a lock screen shows what a push says).
ALTER TABLE users ADD COLUMN push_show_text boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE users DROP COLUMN push_show_text;
