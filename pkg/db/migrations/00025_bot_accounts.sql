-- +goose Up
-- Bot accounts: users that only exist for API tokens. A bot has no usable password and a made-up
-- email; it belongs to one person or one team (bot_owner_*), which manages it. bot_admin_disabled
-- says an instance admin disabled it, so that its owner cannot switch it on again. A deleted bot
-- stays as a row (bot_deleted, disabled, without access and tokens), like people are never deleted:
-- its comments and chat messages keep their place, and so do the replies of other people under them.
ALTER TABLE users
    ADD COLUMN is_bot boolean NOT NULL DEFAULT false,
    ADD COLUMN bot_owner_user_id uuid REFERENCES users ON DELETE CASCADE,
    ADD COLUMN bot_owner_team_id uuid REFERENCES teams ON DELETE SET NULL,
    ADD COLUMN bot_admin_disabled boolean NOT NULL DEFAULT false,
    ADD COLUMN bot_deleted boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT users_bot_owner CHECK (
        (is_bot AND NOT is_admin AND (bot_deleted AND deactivated OR num_nonnulls(bot_owner_user_id, bot_owner_team_id) = 1))
        OR (NOT is_bot AND num_nonnulls(bot_owner_user_id, bot_owner_team_id) = 0 AND NOT bot_admin_disabled AND NOT bot_deleted));
CREATE INDEX users_bot_owner_user_idx ON users (bot_owner_user_id) WHERE bot_owner_user_id IS NOT NULL;
CREATE INDEX users_bot_owner_team_idx ON users (bot_owner_team_id) WHERE bot_owner_team_id IS NOT NULL;

-- The API refuses these too; the triggers make sure that no code path can give a bot more than a
-- team membership: a bot is never a team owner or admin and never owns a board.
-- +goose StatementBegin
CREATE FUNCTION bot_is_never_in_charge() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    account uuid;
BEGIN
    IF TG_TABLE_NAME = 'team_members' THEN
        IF NEW.role = 'member' THEN
            RETURN NEW;
        END IF;
        account := NEW.user_id;
    ELSE
        account := NEW.owner_user_id;
    END IF;
    IF account IS NOT NULL AND EXISTS (SELECT 1 FROM users WHERE id = account AND is_bot) THEN
        RAISE EXCEPTION 'a bot cannot be in charge of a team or a board' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- A person cannot be turned into a bot (or back) after the fact: the ownerships and admin rights
-- the person had would come along.
-- +goose StatementBegin
CREATE FUNCTION is_bot_never_changes() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'an account cannot become a bot or stop being one' USING ERRCODE = 'check_violation';
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_is_bot_is_fixed BEFORE UPDATE OF is_bot ON users
    FOR EACH ROW WHEN (OLD.is_bot IS DISTINCT FROM NEW.is_bot) EXECUTE FUNCTION is_bot_never_changes();
CREATE TRIGGER team_members_no_bot_in_charge BEFORE INSERT OR UPDATE ON team_members
    FOR EACH ROW EXECUTE FUNCTION bot_is_never_in_charge();
CREATE TRIGGER boards_no_bot_owner BEFORE INSERT OR UPDATE OF owner_user_id ON boards
    FOR EACH ROW EXECUTE FUNCTION bot_is_never_in_charge();

-- +goose Down
DROP TRIGGER users_is_bot_is_fixed ON users;
DROP FUNCTION is_bot_never_changes();
DROP TRIGGER boards_no_bot_owner ON boards;
DROP TRIGGER team_members_no_bot_in_charge ON team_members;
DROP FUNCTION bot_is_never_in_charge();
-- Rolling back loses the bots with everything that cascades from them: their tokens, memberships,
-- comments and chat messages (and the replies under those messages).
DELETE FROM users WHERE is_bot;
ALTER TABLE users
    DROP COLUMN bot_deleted,
    DROP COLUMN bot_admin_disabled,
    DROP COLUMN bot_owner_team_id,
    DROP COLUMN bot_owner_user_id,
    DROP COLUMN is_bot;
