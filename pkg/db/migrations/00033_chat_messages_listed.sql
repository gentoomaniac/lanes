-- +goose Up
-- The chat switch now also decides whether every chat message in the user's channels is recorded
-- as a notification (see "Personal notifications" in docs/design.md), which would flood the
-- list for everyone with the old default. It is off by default; users who already get desktop
-- notifications for chat keep getting them.
ALTER TABLE users ALTER COLUMN browser_chat_messages SET DEFAULT false;
UPDATE users SET browser_chat_messages = false WHERE NOT browser_notifications;

-- The cleanup job finds old chat activity by date; the recipients query finds the users who opted in.
CREATE INDEX activity_chat_message_created_idx ON activity (created_at) WHERE kind = 'chat_message';
CREATE INDEX users_browser_chat_messages_idx ON users (id) WHERE browser_chat_messages;

-- +goose Down
-- Lossy: only the default is restored: users who were switched off by the update above stay off.
DROP INDEX users_browser_chat_messages_idx, activity_chat_message_created_idx;
ALTER TABLE users ALTER COLUMN browser_chat_messages SET DEFAULT true;
