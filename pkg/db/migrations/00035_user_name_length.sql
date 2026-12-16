-- +goose Up
-- A display name is at most 100 characters (docs/design.md, "Display names"); the API checks it
-- and this is the rule for every path that writes one. Longer names that exist are cut.
UPDATE users SET name = coalesce(nullif(btrim(left(name, 100)), ''), 'User') WHERE char_length(name) > 100;
ALTER TABLE users ADD CONSTRAINT users_name_length CHECK (char_length(name) <= 100);

-- +goose Down
-- Lossy: only the limit goes; the names the Up cut stay cut.
ALTER TABLE users DROP CONSTRAINT users_name_length;
