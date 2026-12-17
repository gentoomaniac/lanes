-- +goose Up
-- A personal inbox is a row of boards with kind 'inbox' (see "Personal inbox" in docs/design.md).
-- The access function answers 0 for it for everybody, so that every listing, search and check
-- that asks "may this user read this board?" fails closed; the owner reaches the cards only
-- through inbox_access_level, which the Go handlers of a card name one by one.
ALTER TABLE boards ADD COLUMN kind text NOT NULL DEFAULT 'board' CHECK (kind IN ('board', 'inbox'));

-- The database says the same as the API, so that a bug in Go cannot share an inbox: it has an
-- owning account, is visible to nobody else, is no template, has link previews off (the server
-- never fetches for it) and shows its card history to the owner, who is an editor at the door.
ALTER TABLE boards ADD CONSTRAINT boards_inbox_is_private CHECK (
    kind = 'board' OR (
        owner_user_id IS NOT NULL AND visibility = 'members' AND NOT is_template
        AND NOT link_previews_enabled AND activity_editors));
CREATE UNIQUE INDEX boards_one_inbox_per_owner ON boards (owner_user_id) WHERE kind = 'inbox';

-- +goose StatementBegin
CREATE FUNCTION inbox_is_never_shared() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'boards' THEN
        RAISE EXCEPTION 'an inbox keeps its kind, owner and visibility' USING ERRCODE = 'check_violation';
    END IF;
    IF EXISTS (SELECT 1 FROM boards WHERE id = NEW.board_id AND kind = 'inbox') THEN
        RAISE EXCEPTION 'an inbox has no members' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER boards_inbox_is_fixed BEFORE UPDATE OF kind, owner_user_id, visibility ON boards
    FOR EACH ROW WHEN (OLD.kind IS DISTINCT FROM NEW.kind
        OR (OLD.kind = 'inbox' AND (OLD.owner_user_id IS DISTINCT FROM NEW.owner_user_id
                                    OR OLD.visibility IS DISTINCT FROM NEW.visibility)))
    EXECUTE FUNCTION inbox_is_never_shared();
CREATE TRIGGER board_members_no_inbox BEFORE INSERT OR UPDATE ON board_members
    FOR EACH ROW EXECUTE FUNCTION inbox_is_never_shared();
CREATE TRIGGER board_member_teams_no_inbox BEFORE INSERT OR UPDATE ON board_member_teams
    FOR EACH ROW EXECUTE FUNCTION inbox_is_never_shared();

-- An inbox has no chat.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION create_board_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.kind = 'board' THEN
        INSERT INTO chat_channels (kind, board_id) VALUES ('board', NEW.id);
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- The same function as in migration 14, closed for an inbox: nobody has any access to it, its
-- owner included.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION board_access_level(p_board uuid, p_user uuid) RETURNS integer
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN EXISTS (SELECT 1 FROM boards WHERE id = p_board AND kind = 'inbox') THEN 0 ELSE (
        SELECT coalesce(max(level), 0) FROM (
            SELECT 4 AS level FROM boards WHERE id = p_board AND owner_user_id = p_user
            UNION ALL
            SELECT CASE WHEN tm.role IN ('owner', 'admin') THEN 4 ELSE 3 END
            FROM boards b JOIN team_members tm ON tm.team_id = b.owner_team_id
            WHERE b.id = p_board AND tm.user_id = p_user
            UNION ALL
            SELECT CASE role WHEN 'editor' THEN 3 ELSE 2 END
            FROM board_members WHERE board_id = p_board AND user_id = p_user
            UNION ALL
            SELECT CASE bt.role WHEN 'editor' THEN 3 ELSE 2 END
            FROM board_member_teams bt JOIN team_members tm ON tm.team_id = bt.team_id
            WHERE bt.board_id = p_board AND tm.user_id = p_user
            UNION ALL
            SELECT 1 FROM boards
            WHERE id = p_board AND (visibility = 'world' OR (visibility = 'instance' AND p_user IS NOT NULL))
        ) levels
    ) END
$$;
-- +goose StatementEnd

-- The door: the one access an inbox has. The owner is an editor (3), nobody else has any; the
-- user is NULL for logged-out visitors. Least privilege: every owner-only action is a board
-- route that stays closed, and an editor can do all that the door's handlers need.
-- +goose StatementBegin
CREATE FUNCTION inbox_access_level(p_board uuid, p_user uuid) RETURNS integer
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN EXISTS (
        SELECT 1 FROM boards WHERE id = p_board AND kind = 'inbox' AND owner_user_id = p_user
    ) THEN 3 ELSE 0 END
$$;
-- +goose StatementEnd

-- +goose Down
-- Refuses while an inbox exists: without the kind the database would no longer keep it private,
-- and an old release would show it as a board, to everybody an admin or a later change gives it to.
-- Rolling back needs the owners to move or delete their inbox cards (the board then goes with the
-- last of them only by hand), or a conversion by hand that the operator decides on.
-- The table is locked first (the Down runs in one transaction), so that an inbox cannot be made
-- between the check and the rest of the rollback.
LOCK TABLE boards IN SHARE ROW EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM boards WHERE kind = 'inbox') THEN
        RAISE EXCEPTION 'cannot roll back: personal inboxes exist; their owners move or delete the cards and the inbox boards are deleted by hand, or convert them by hand first';
    END IF;
END $$;
-- +goose StatementEnd
DROP TRIGGER board_member_teams_no_inbox ON board_member_teams;
DROP TRIGGER board_members_no_inbox ON board_members;
DROP TRIGGER boards_inbox_is_fixed ON boards;
DROP FUNCTION inbox_is_never_shared();
DROP FUNCTION inbox_access_level(uuid, uuid);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION board_access_level(p_board uuid, p_user uuid) RETURNS integer
LANGUAGE sql STABLE AS $$
    SELECT coalesce(max(level), 0) FROM (
        SELECT 4 AS level FROM boards WHERE id = p_board AND owner_user_id = p_user
        UNION ALL
        SELECT CASE WHEN tm.role IN ('owner', 'admin') THEN 4 ELSE 3 END
        FROM boards b JOIN team_members tm ON tm.team_id = b.owner_team_id
        WHERE b.id = p_board AND tm.user_id = p_user
        UNION ALL
        SELECT CASE role WHEN 'editor' THEN 3 ELSE 2 END
        FROM board_members WHERE board_id = p_board AND user_id = p_user
        UNION ALL
        SELECT CASE bt.role WHEN 'editor' THEN 3 ELSE 2 END
        FROM board_member_teams bt JOIN team_members tm ON tm.team_id = bt.team_id
        WHERE bt.board_id = p_board AND tm.user_id = p_user
        UNION ALL
        SELECT 1 FROM boards
        WHERE id = p_board AND (visibility = 'world' OR (visibility = 'instance' AND p_user IS NOT NULL))
    ) levels
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION create_board_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO chat_channels (kind, board_id) VALUES ('board', NEW.id);
    RETURN NEW;
END $$;
-- +goose StatementEnd

DROP INDEX boards_one_inbox_per_owner;
ALTER TABLE boards DROP CONSTRAINT boards_inbox_is_private;
ALTER TABLE boards DROP COLUMN kind;
