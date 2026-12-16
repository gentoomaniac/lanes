-- +goose Up
-- Colour fields hold a short colour name or #rrggbb, board backgrounds color:#rrggbb, gradient:<name> or
-- image:<id> (docs/design.md, "Content limits"). The API checks them; the CHECKs are the backstop.
-- Values stored before this that do not fit are replaced by a safe default first.
UPDATE labels SET color = 'gray' WHERE color !~ '^([a-z]{1,24}|#[0-9a-fA-F]{6})$';
UPDATE cards SET cover_color = NULL WHERE cover_color !~ '^([a-z]{1,24}|#[0-9a-fA-F]{6})$';
UPDATE users SET avatar_color = '#5c5878' WHERE avatar_color !~ '^([a-z]{1,24}|#[0-9a-fA-F]{6})$';
UPDATE boards SET background = 'color:#5c5878'
    WHERE background !~ '^(color:#[0-9a-fA-F]{6}|gradient:[a-z]{1,24}|image:[0-9a-f-]{36})$';
UPDATE users SET color_theme = '' WHERE char_length(color_theme) > 40;

ALTER TABLE labels ADD CONSTRAINT labels_color_shape CHECK (color ~ '^([a-z]{1,24}|#[0-9a-fA-F]{6})$');
ALTER TABLE cards ADD CONSTRAINT cards_cover_color_shape CHECK (cover_color ~ '^([a-z]{1,24}|#[0-9a-fA-F]{6})$');
ALTER TABLE users ADD CONSTRAINT users_avatar_color_shape CHECK (avatar_color ~ '^([a-z]{1,24}|#[0-9a-fA-F]{6})$');
ALTER TABLE boards ADD CONSTRAINT boards_background_shape
    CHECK (background ~ '^(color:#[0-9a-fA-F]{6}|gradient:[a-z]{1,24}|image:[0-9a-f-]{36})$');
ALTER TABLE users ADD CONSTRAINT users_color_theme_length CHECK (char_length(color_theme) <= 40);

-- +goose Down
-- Lossy: only the checks go; the colors the Up replaced stay replaced.
ALTER TABLE labels DROP CONSTRAINT labels_color_shape;
ALTER TABLE cards DROP CONSTRAINT cards_cover_color_shape;
ALTER TABLE users DROP CONSTRAINT users_avatar_color_shape;
ALTER TABLE boards DROP CONSTRAINT boards_background_shape;
ALTER TABLE users DROP CONSTRAINT users_color_theme_length;
