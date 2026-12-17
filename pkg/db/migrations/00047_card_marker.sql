-- +goose Up
-- A card's marker: one emoji in its canonical form (pkg/emoji), set by hand or by a list
-- automation, see "List automation" in docs/design.md. The byte limit is the one of pkg/emoji.
ALTER TABLE cards ADD COLUMN marker text CHECK (octet_length(marker) <= 64);

-- +goose Down
ALTER TABLE cards DROP COLUMN marker;
