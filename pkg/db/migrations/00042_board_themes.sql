-- +goose Up
-- A board's own colour theme (same strings as users.color_theme, see pkg/api/theme.go); empty
-- means none, people keep their own. Everybody who opens the board and has use_board_themes on
-- sees it. show_board_backgrounds is the separate option to hide the boards' colours and photos.
ALTER TABLE boards ADD COLUMN color_theme text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN use_board_themes boolean NOT NULL DEFAULT true;
ALTER TABLE users ADD COLUMN show_board_backgrounds boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE users DROP COLUMN show_board_backgrounds;
ALTER TABLE users DROP COLUMN use_board_themes;
ALTER TABLE boards DROP COLUMN color_theme;
