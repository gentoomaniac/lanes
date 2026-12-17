-- +goose Up
-- The digest of mail copies (see "Web Push and mail copies" in docs/design.md): a notification is
-- pending until a digest took it (or gave up on it, mailed_at is set either way), and the user
-- keeps when the last digest left and how often the mail server refused the address.
ALTER TABLE notifications ADD COLUMN mailed_at timestamptz;
-- What the digest job scans: the unread notifications nobody handled yet, per user.
CREATE INDEX notifications_unmailed_idx ON notifications (user_id, id) WHERE mailed_at IS NULL AND read_at IS NULL;

ALTER TABLE users
    ADD COLUMN notification_mail_last_at timestamptz,
    -- Runs in a row in which the mail server refused the address for good (a 5xx reply to RCPT TO),
    -- and when the first of them was.
    ADD COLUMN notification_mail_refusals smallint NOT NULL DEFAULT 0,
    ADD COLUMN notification_mail_first_refusal_at timestamptz,
    -- No digest is tried before this: the wait after a failed mail.
    ADD COLUMN notification_mail_retry_at timestamptz,
    -- When the refusals switched the copies off; the settings page says why until they are turned on again.
    ADD COLUMN notification_mail_refused_at timestamptz;
CREATE INDEX users_mail_notifications_idx ON users (id) WHERE mail_notifications;

-- +goose Down
DROP INDEX users_mail_notifications_idx;
ALTER TABLE users
    DROP COLUMN notification_mail_last_at,
    DROP COLUMN notification_mail_refusals,
    DROP COLUMN notification_mail_first_refusal_at,
    DROP COLUMN notification_mail_retry_at,
    DROP COLUMN notification_mail_refused_at;
DROP INDEX notifications_unmailed_idx;
ALTER TABLE notifications DROP COLUMN mailed_at;
