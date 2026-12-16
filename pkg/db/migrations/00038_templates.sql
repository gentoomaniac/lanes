-- +goose Up
-- Board and card templates (docs/design.md, "Templates"): a flag on the board or card, nothing else.
ALTER TABLE boards ADD COLUMN is_template boolean NOT NULL DEFAULT false;
ALTER TABLE cards ADD COLUMN is_template boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE cards DROP COLUMN is_template;
ALTER TABLE boards DROP COLUMN is_template;
