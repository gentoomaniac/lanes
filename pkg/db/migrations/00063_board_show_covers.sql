-- +goose Up
-- Whether the board's cards show their cover image and colour (see "Hiding covers" under "Attachments" in docs/design.md);
-- the covers themselves stay untouched.
ALTER TABLE boards ADD COLUMN show_covers boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE boards DROP COLUMN show_covers;
