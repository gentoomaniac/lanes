-- +goose Up
-- Card numbers and board slugs, see "Card numbers and board slugs" in docs/design.md.

-- A slug is a board's short name (LT in LT-42); renamed boards keep their old slugs as aliases.
-- The board reference is SET NULL, not CASCADE: the slugs of a deleted board stay reserved until
-- an admin releases them, so that an old LT-42 never leads to another board by chance.
CREATE TABLE board_slugs (
    slug       text PRIMARY KEY CHECK (slug ~ '^[A-Z][A-Z0-9]{1,9}$'),
    board_id   uuid REFERENCES boards ON DELETE SET NULL,
    is_current boolean NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX board_slugs_current_idx ON board_slugs (board_id) WHERE is_current;
CREATE INDEX board_slugs_board_id_idx ON board_slugs (board_id);

ALTER TABLE boards ADD COLUMN next_card_number integer NOT NULL DEFAULT 1;
ALTER TABLE cards ADD COLUMN number integer;
UPDATE cards SET number = numbered.number
FROM (SELECT id, row_number() OVER (PARTITION BY board_id ORDER BY created_at, id) AS number FROM cards) numbered
WHERE cards.id = numbered.id;
UPDATE boards SET next_card_number = coalesce((SELECT max(number) + 1 FROM cards WHERE cards.board_id = boards.id), 1);
-- No default: an insert path that forgets the number must fail, not guess one.
ALTER TABLE cards ALTER COLUMN number SET NOT NULL;
ALTER TABLE cards ADD CONSTRAINT cards_board_number_key UNIQUE (board_id, number);

-- The initials of the title's words (ASCII letters only), else its first two letters, else B.
-- A slug has two to ten characters, so a one-letter base only exists with a digit behind it.
-- +goose StatementBegin
CREATE FUNCTION suggest_board_slug(p_title text) RETURNS text LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE
    initials text := '';
    word text[];
    letters text;
BEGIN
    FOR word IN SELECT regexp_matches(p_title, '[A-Za-z]+', 'g') LOOP
        initials := initials || upper(left(word[1], 1));
    END LOOP;
    initials := left(initials, 5);
    IF length(initials) >= 2 THEN
        RETURN initials;
    END IF;
    letters := upper(left(regexp_replace(p_title, '[^A-Za-z]', '', 'g'), 2));
    IF letters = '' THEN
        RETURN 'B';
    END IF;
    RETURN letters;
END
$$;
-- +goose StatementEnd

-- Gives the board the first free slug of its suggestion with a number appended. Two creates can
-- pick the same one: the insert does nothing when the slug is taken (a unique violation would
-- abort the caller's transaction), and the next candidate is tried. Used by board create, the
-- Trello import and this migration, so that they cannot drift apart.
-- +goose StatementBegin
CREATE FUNCTION claim_board_slug(p_board_id uuid, p_title text) RETURNS text LANGUAGE plpgsql AS $$
DECLARE
    base text := suggest_board_slug(p_title);
    suffix integer := CASE WHEN length(base) >= 2 THEN 0 ELSE 1 END;
    candidate text;
    claimed text;
BEGIN
    LOOP
        candidate := base || CASE WHEN suffix = 0 THEN '' ELSE suffix::text END;
        INSERT INTO board_slugs (slug, board_id) VALUES (candidate, p_board_id)
        ON CONFLICT DO NOTHING RETURNING slug INTO claimed;
        IF claimed IS NOT NULL THEN
            RETURN claimed;
        END IF;
        suffix := suffix + 1;
        IF suffix > 99999 THEN
            RAISE EXCEPTION 'no free board slug for %', base;
        END IF;
    END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    existing record;
BEGIN
    FOR existing IN SELECT id, title FROM boards ORDER BY created_at, id LOOP
        PERFORM claim_board_slug(existing.id, existing.title);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION claim_board_slug(uuid, text);
DROP FUNCTION suggest_board_slug(text);
ALTER TABLE cards DROP CONSTRAINT cards_board_number_key;
ALTER TABLE cards DROP COLUMN number;
ALTER TABLE boards DROP COLUMN next_card_number;
DROP TABLE board_slugs;
