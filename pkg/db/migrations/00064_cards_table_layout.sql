-- +goose Up
-- How the person wants the table of the cards page: the roomy standard one or the dense compact
-- one (a display preference like show_board_backgrounds, set on the Preferences page).
ALTER TABLE users ADD COLUMN cards_table text NOT NULL DEFAULT 'standard' CHECK (cards_table IN ('standard', 'compact'));

-- +goose Down
ALTER TABLE users DROP COLUMN cards_table;
