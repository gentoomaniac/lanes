-- +goose Up
-- New accounts start with the brand slate (docs/brand.md) instead of the old blue; existing
-- users keep the colour they have.
ALTER TABLE users ALTER COLUMN avatar_color SET DEFAULT '#5c5878';

-- +goose Down
ALTER TABLE users ALTER COLUMN avatar_color SET DEFAULT '#0079bf';
