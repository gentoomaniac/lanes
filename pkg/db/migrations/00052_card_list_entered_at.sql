-- +goose Up
-- When a card entered its list, for the clean-up of a list after N days (see "List automation",
-- "Clean-up after N days" in docs/design.md). An insert needs no code: the default is the entry.
ALTER TABLE cards ADD COLUMN list_entered_at timestamptz NOT NULL DEFAULT now();

-- Every open card gets the latest of the entries that put it into its current list, else its
-- creation (it was created there), or the latest restore of its board that the audit log still has
-- (a restore shows the card again, and nothing else records it). An archived card gets its time when it is restored (trigger
-- below). Runs before the index and the triggers exist, so the index is built once on the final
-- values and no trigger fires.
UPDATE cards c SET list_entered_at = greatest(
    coalesce((
        SELECT max(a.created_at) FROM activity a
        WHERE a.card_id = c.id
          AND (a.kind IN ('card_restored', 'card_added_from_inbox')
               OR (a.kind = 'card_moved' AND a.data->>'to_list_id' = c.list_id::text))
    ), c.created_at),
    (SELECT max(l.at) FROM audit_log l WHERE l.kind = 'board.restored' AND l.target_type = 'board' AND l.target_id = c.board_id::text))
WHERE NOT c.archived;

CREATE INDEX cards_list_entered_idx ON cards (list_id, list_entered_at)
    WHERE NOT archived AND NOT is_template;

-- Whatever writes cards.list_id (moves, the inbox, automations) restarts the clock, and so does
-- a restore and a template card made normal. The condition is in WHEN because patchCard sets
-- archived on every edit; a move within a list (the same list_id) keeps the time.
-- +goose StatementBegin
CREATE FUNCTION cards_restart_list_entered() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.list_entered_at = now();
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER cards_list_entered BEFORE UPDATE OF list_id, archived, is_template ON cards
    FOR EACH ROW WHEN (NEW.list_id IS DISTINCT FROM OLD.list_id
        OR (OLD.archived AND NOT NEW.archived)
        OR (OLD.is_template AND NOT NEW.is_template))
    EXECUTE FUNCTION cards_restart_list_entered();

-- A restored list or board restarts the clocks of its open cards: they were hidden, and a clean-up
-- must not archive them for that time. Open-to-open writes (patchList and patchBoard set archived
-- on every request) fire nothing.
-- +goose StatementBegin
CREATE FUNCTION lists_restart_cards_entered() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE cards SET list_entered_at = now() WHERE list_id = NEW.id AND NOT archived;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER lists_restored AFTER UPDATE OF archived ON lists
    FOR EACH ROW WHEN (OLD.archived AND NOT NEW.archived)
    EXECUTE FUNCTION lists_restart_cards_entered();

-- +goose StatementBegin
CREATE FUNCTION boards_restart_cards_entered() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE cards SET list_entered_at = now() WHERE board_id = NEW.id AND NOT archived;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER boards_restored AFTER UPDATE OF archived ON boards
    FOR EACH ROW WHEN (OLD.archived AND NOT NEW.archived)
    EXECUTE FUNCTION boards_restart_cards_entered();

-- +goose Down
DROP TRIGGER boards_restored ON boards;
DROP FUNCTION boards_restart_cards_entered();
DROP TRIGGER lists_restored ON lists;
DROP FUNCTION lists_restart_cards_entered();
DROP TRIGGER cards_list_entered ON cards;
DROP FUNCTION cards_restart_list_entered();
DROP INDEX cards_list_entered_idx;
ALTER TABLE cards DROP COLUMN list_entered_at;
