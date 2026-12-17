-- +goose Up
-- Mail copies of notifications (see "Web Push and mail copies" in docs/design.md). They are off
-- until the user turns them on, and they go only to an address that a mailed link confirmed.
ALTER TABLE users
    ADD COLUMN mail_notifications boolean NOT NULL DEFAULT false,
    ADD COLUMN mail_mentions      boolean NOT NULL DEFAULT true,
    ADD COLUMN mail_added         boolean NOT NULL DEFAULT true,
    ADD COLUMN mail_due_soon      boolean NOT NULL DEFAULT true,
    ADD COLUMN mail_card_updates  boolean NOT NULL DEFAULT true,
    ADD COLUMN mail_digest_minutes integer NOT NULL DEFAULT 10 CHECK (mail_digest_minutes IN (5, 10, 30, 60)),
    -- The address a confirmation link proved; copies are sent only while it equals email.
    ADD COLUMN notification_mail_confirmed_email text,
    -- When copies were last turned on: older notifications are never mailed.
    ADD COLUMN notification_mail_since timestamptz;

-- The link of the confirmation mail: the hash of its token, the address it confirms and its
-- expiry. A user has at most one; a new mail replaces it (the shape of password_resets).
CREATE TABLE notification_mail_confirmations (
    user_id    uuid        PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    token_hash bytea       NOT NULL UNIQUE,
    email      text        NOT NULL,
    expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE notification_mail_confirmations;
ALTER TABLE users
    DROP COLUMN mail_notifications,
    DROP COLUMN mail_mentions,
    DROP COLUMN mail_added,
    DROP COLUMN mail_due_soon,
    DROP COLUMN mail_card_updates,
    DROP COLUMN mail_digest_minutes,
    DROP COLUMN notification_mail_confirmed_email,
    DROP COLUMN notification_mail_since;
