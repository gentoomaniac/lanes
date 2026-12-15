-- +goose Up
-- The uploaded avatar of a user (docs/design.md, "Avatars"): the storage key of the 256x256 PNG,
-- and when it was set, which versions the URL so that browsers may cache it for good.
ALTER TABLE users
    ADD COLUMN avatar_key text,
    ADD COLUMN avatar_updated_at timestamptz,
    ADD CONSTRAINT users_avatar_check CHECK ((avatar_key IS NULL) = (avatar_updated_at IS NULL));

-- +goose Down
ALTER TABLE users DROP COLUMN avatar_updated_at, DROP COLUMN avatar_key;
