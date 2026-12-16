-- +goose Up
-- Which events a user's browser shows as desktop notifications (see "Browser notifications" in
-- docs/design.md). Everything is off until the user turns the master switch on, which their
-- browser asks permission for.
ALTER TABLE users
    ADD COLUMN browser_notifications  boolean NOT NULL DEFAULT false,
    ADD COLUMN browser_chat_messages  boolean NOT NULL DEFAULT true,
    ADD COLUMN browser_mentions       boolean NOT NULL DEFAULT true,
    ADD COLUMN browser_card_updates   boolean NOT NULL DEFAULT true,
    ADD COLUMN browser_added          boolean NOT NULL DEFAULT true,
    ADD COLUMN browser_due_soon       boolean NOT NULL DEFAULT true,
    ADD COLUMN browser_only_hidden    boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE users
    DROP COLUMN browser_notifications,
    DROP COLUMN browser_chat_messages,
    DROP COLUMN browser_mentions,
    DROP COLUMN browser_card_updates,
    DROP COLUMN browser_added,
    DROP COLUMN browser_due_soon,
    DROP COLUMN browser_only_hidden;
