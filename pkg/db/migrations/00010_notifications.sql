-- +goose Up
-- The activity log grows to cover team and chat events: a row belongs to a board, a team or
-- both (a chat mention names the channel's board or team).
ALTER TABLE activity ALTER COLUMN board_id DROP NOT NULL;
ALTER TABLE activity
    ADD COLUMN team_id         uuid REFERENCES teams ON DELETE CASCADE,
    ADD COLUMN chat_message_id uuid REFERENCES chat_messages ON DELETE SET NULL,
    ADD CHECK (board_id IS NOT NULL OR team_id IS NOT NULL);

ALTER TABLE users
    ADD COLUMN watch_created_boards boolean NOT NULL DEFAULT true,
    ADD COLUMN watch_created_cards  boolean NOT NULL DEFAULT true,
    ADD COLUMN watch_cards_added_to boolean NOT NULL DEFAULT true;

-- object_id points at a card, list or board, depending on object_kind, so it has no foreign
-- key; triggers below remove the watches of deleted objects. The primary key serves the
-- fan-out, which looks up the watchers of an object.
CREATE TABLE watches (
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    object_kind text NOT NULL CHECK (object_kind IN ('card', 'list', 'board')),
    object_id   uuid NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (object_kind, object_id, user_id)
);
CREATE INDEX watches_user_idx ON watches (user_id);

-- +goose StatementBegin
CREATE FUNCTION delete_watches_of_object() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM watches WHERE object_kind = TG_ARGV[0] AND object_id = OLD.id;
    RETURN OLD;
END $$;
-- +goose StatementEnd

CREATE TRIGGER cards_delete_watches AFTER DELETE ON cards
    FOR EACH ROW EXECUTE FUNCTION delete_watches_of_object('card');
CREATE TRIGGER lists_delete_watches AFTER DELETE ON lists
    FOR EACH ROW EXECUTE FUNCTION delete_watches_of_object('list');
CREATE TRIGGER boards_delete_watches AFTER DELETE ON boards
    FOR EACH ROW EXECUTE FUNCTION delete_watches_of_object('board');

CREATE TABLE notifications (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    activity_id bigint NOT NULL REFERENCES activity ON DELETE CASCADE,
    read_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, activity_id)
);
-- The panel lists a user's notifications newest first; the badge counts the unread ones.
CREATE INDEX notifications_user_idx ON notifications (user_id, id DESC);
CREATE INDEX notifications_unread_idx ON notifications (user_id, id DESC) WHERE read_at IS NULL;
CREATE INDEX notifications_created_idx ON notifications (created_at);
CREATE INDEX activity_card_idx ON activity (card_id) WHERE card_id IS NOT NULL;

-- The (card, due date) pairs the due-soon job reminded of, so that a due date that comes back
-- (A, B, A) is not reminded twice. Rows of long-past due dates are deleted by the job.
CREATE TABLE due_reminders (
    card_id uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    due_at  timestamptz NOT NULL,
    PRIMARY KEY (card_id, due_at)
);
CREATE INDEX due_reminders_due_idx ON due_reminders (due_at);
CREATE INDEX cards_due_idx ON cards (due_at) WHERE due_at IS NOT NULL AND NOT due_complete AND NOT archived;

-- +goose Down
DROP INDEX cards_due_idx, activity_card_idx;
DROP TABLE due_reminders, notifications, watches;
DROP TRIGGER cards_delete_watches ON cards;
DROP TRIGGER lists_delete_watches ON lists;
DROP TRIGGER boards_delete_watches ON boards;
DROP FUNCTION delete_watches_of_object;
ALTER TABLE users DROP COLUMN watch_created_boards, DROP COLUMN watch_created_cards, DROP COLUMN watch_cards_added_to;
-- Lossy: the activity rows of teams and chat have no board and are deleted.
DELETE FROM activity WHERE board_id IS NULL;
ALTER TABLE activity DROP COLUMN chat_message_id, DROP COLUMN team_id;
ALTER TABLE activity ALTER COLUMN board_id SET NOT NULL;
