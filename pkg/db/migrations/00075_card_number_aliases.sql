-- +goose Up
-- A card that moves to another board takes that board's next number; its old (board, number)
-- stays here as an alias that resolves to the card (see "Moving cards between boards" in
-- docs/design.md). A separate table, not a column of cards, because a card has any number of old
-- references: one per board it left, at most one per board (a card that comes back takes its
-- old number back and the alias is deleted). The primary key is the lookup. Deleting the board
-- or the card the alias names deletes the alias; the number itself stays burnt in the counter.
CREATE TABLE card_number_aliases (
    board_id uuid        NOT NULL REFERENCES boards ON DELETE CASCADE,
    number   integer     NOT NULL CHECK (number > 0),
    card_id  uuid        NOT NULL REFERENCES cards  ON DELETE CASCADE,
    moved_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (board_id, number),
    UNIQUE (card_id, board_id)
);
CREATE INDEX card_number_aliases_card_idx ON card_number_aliases (card_id);

-- Two invariants, in this order of strength: an alias is never the live (board, number) of a
-- card, and a card has no alias on the board it is on, whatever the number. Both triggers take
-- the board row FOR SHARE first: every writer of a card number or an alias holds that row FOR
-- UPDATE (the transaction plan), so a backstop that waits for it sees committed state and is no
-- race under READ COMMITTED. It does not serialise writers by itself. The write order of a move
-- keeps every statement valid: delete the alias on the target, update the card, insert the alias
-- of the source.
-- +goose StatementBegin
CREATE FUNCTION cards_refuse_aliased_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM boards WHERE id = NEW.board_id FOR SHARE;
    IF EXISTS (SELECT 1 FROM card_number_aliases
               WHERE (board_id = NEW.board_id AND number = NEW.number)
                  OR (card_id = NEW.id AND board_id = NEW.board_id)) THEN
        RAISE EXCEPTION 'card number % of board % is an alias or the card has an alias there', NEW.number, NEW.board_id
            USING ERRCODE = 'unique_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER cards_aliased_number BEFORE INSERT OR UPDATE OF board_id, number ON cards
    FOR EACH ROW EXECUTE FUNCTION cards_refuse_aliased_number();

-- +goose StatementBegin
CREATE FUNCTION card_number_aliases_refuse_live_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM boards WHERE id = NEW.board_id FOR SHARE;
    IF EXISTS (SELECT 1 FROM cards
               WHERE (board_id = NEW.board_id AND number = NEW.number)
                  OR (id = NEW.card_id AND board_id = NEW.board_id)) THEN
        RAISE EXCEPTION 'number % of board % is live, or the card is on that board', NEW.number, NEW.board_id
            USING ERRCODE = 'unique_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER card_number_aliases_live_number BEFORE INSERT OR UPDATE ON card_number_aliases
    FOR EACH ROW EXECUTE FUNCTION card_number_aliases_refuse_live_number();

-- A link of a board-local link type joins cards of that board only. The create route enforces
-- it; this is the backstop for the move of a card, which converts or drops such links first
-- (without it a link of a local type between boards would make the type's board undeletable, as
-- card_links.link_type_id has no cascade). Cards have never moved, so no row breaks it today; the
-- DELETE is for a database that was edited by hand.
DELETE FROM card_links l USING link_types t, cards c
WHERE t.id = l.link_type_id AND t.board_id IS NOT NULL
  AND c.id IN (l.from_card_id, l.to_card_id) AND c.board_id <> t.board_id;

-- +goose StatementBegin
CREATE FUNCTION card_links_require_type_board() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    type_board uuid;
BEGIN
    SELECT board_id INTO type_board FROM link_types WHERE id = NEW.link_type_id;
    IF type_board IS NULL THEN
        RETURN NULL;
    END IF;
    PERFORM 1 FROM boards WHERE id = type_board FOR SHARE;
    IF EXISTS (SELECT 1 FROM cards WHERE id IN (NEW.from_card_id, NEW.to_card_id) AND board_id <> type_board) THEN
        RAISE EXCEPTION 'a link of a board-local type joins cards of that board only'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER card_links_type_board AFTER INSERT OR UPDATE ON card_links
    FOR EACH ROW EXECUTE FUNCTION card_links_require_type_board();

-- +goose StatementBegin
CREATE FUNCTION cards_keep_local_links_on_board() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM boards WHERE id = NEW.board_id FOR SHARE;
    IF EXISTS (SELECT 1 FROM card_links l JOIN link_types t ON t.id = l.link_type_id
               WHERE NEW.id IN (l.from_card_id, l.to_card_id)
                 AND t.board_id IS NOT NULL AND t.board_id <> NEW.board_id) THEN
        RAISE EXCEPTION 'a card with links of a type local to its board cannot leave that board'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER cards_local_links AFTER UPDATE OF board_id ON cards
    FOR EACH ROW WHEN (NEW.board_id IS DISTINCT FROM OLD.board_id)
    EXECUTE FUNCTION cards_keep_local_links_on_board();

-- +goose Down
DROP TRIGGER cards_local_links ON cards;
DROP FUNCTION cards_keep_local_links_on_board();
DROP TRIGGER card_links_type_board ON card_links;
DROP FUNCTION card_links_require_type_board();
DROP TRIGGER card_number_aliases_live_number ON card_number_aliases;
DROP FUNCTION card_number_aliases_refuse_live_number();
DROP TRIGGER cards_aliased_number ON cards;
DROP FUNCTION cards_refuse_aliased_number();
DROP TABLE card_number_aliases;
