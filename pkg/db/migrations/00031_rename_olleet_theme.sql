-- +goose Up
-- The classic blue colour theme is called Ollert now (user, 2026-12-16); stored choices follow.
UPDATE users SET color_theme = 'ollert' WHERE color_theme = 'olleet';
UPDATE server_settings SET value = '"ollert"' WHERE key = 'default_color_theme' AND value = '"olleet"';

-- +goose Down
UPDATE users SET color_theme = 'olleet' WHERE color_theme = 'ollert';
UPDATE server_settings SET value = '"olleet"' WHERE key = 'default_color_theme' AND value = '"ollert"';
