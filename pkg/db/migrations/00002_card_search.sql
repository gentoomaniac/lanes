-- +goose Up
-- Trigram indexes let ILIKE '%word%' on card titles and descriptions use an index (for 3+
-- characters) instead of reading every card.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX cards_title_trgm_idx ON cards USING gin (title gin_trgm_ops);
CREATE INDEX cards_description_trgm_idx ON cards USING gin (description gin_trgm_ops);

-- +goose Down
DROP INDEX cards_description_trgm_idx, cards_title_trgm_idx;
DROP EXTENSION pg_trgm;
