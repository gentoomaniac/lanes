-- +goose Up
-- Every team and every board has exactly one channel. Triggers create it together with the
-- team or board, so no handler has to remember to; deleting the team or board deletes the
-- channel and its messages.
CREATE TABLE chat_channels (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind       text NOT NULL CHECK (kind IN ('team', 'board')),
    team_id    uuid UNIQUE REFERENCES teams ON DELETE CASCADE,
    board_id   uuid UNIQUE REFERENCES boards ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'team' AND team_id IS NOT NULL AND board_id IS NULL)
        OR (kind = 'board' AND board_id IS NOT NULL AND team_id IS NULL))
);

INSERT INTO chat_channels (kind, team_id) SELECT 'team', id FROM teams;
INSERT INTO chat_channels (kind, board_id) SELECT 'board', id FROM boards;

-- +goose StatementBegin
CREATE FUNCTION create_team_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO chat_channels (kind, team_id) VALUES ('team', NEW.id);
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION create_board_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO chat_channels (kind, board_id) VALUES ('board', NEW.id);
    RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER teams_create_channel AFTER INSERT ON teams
    FOR EACH ROW EXECUTE FUNCTION create_team_channel();
CREATE TRIGGER boards_create_channel AFTER INSERT ON boards
    FOR EACH ROW EXECUTE FUNCTION create_board_channel();

-- parent_id makes a reply; replies are one level deep (checked by the API). A deleted message
-- keeps its row so that threads stay intact, but its body is emptied.
CREATE TABLE chat_messages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    channel_id uuid NOT NULL REFERENCES chat_channels ON DELETE CASCADE,
    parent_id  uuid REFERENCES chat_messages ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    body       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at  timestamptz,
    deleted_at timestamptz
);
-- Paging through a channel's top-level messages, and unread counts over all of them.
CREATE INDEX chat_messages_channel_idx ON chat_messages (channel_id, created_at DESC, id DESC);
CREATE INDEX chat_messages_parent_idx ON chat_messages (parent_id, created_at) WHERE parent_id IS NOT NULL;

CREATE TABLE chat_reads (
    channel_id   uuid NOT NULL REFERENCES chat_channels ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    last_read_at timestamptz NOT NULL,
    PRIMARY KEY (channel_id, user_id)
);

-- +goose Down
DROP TABLE chat_reads, chat_messages;
DROP TRIGGER boards_create_channel ON boards;
DROP TRIGGER teams_create_channel ON teams;
DROP FUNCTION create_board_channel, create_team_channel;
DROP TABLE chat_channels;
