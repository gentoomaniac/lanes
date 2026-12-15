-- +goose Up
-- The user's colour theme: a preset id or custom colours (see pkg/api/theme.go). Empty means the
-- instance default applies.
ALTER TABLE users ADD COLUMN color_theme text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN color_theme;
