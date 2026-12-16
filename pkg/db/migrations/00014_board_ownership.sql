-- +goose Up
-- A board has an owner, an account or a team, and a creator (see "Board ownership and access" in
-- docs/design.md). People and teams are members with the role editor or viewer; the visibility
-- says who else may read the board.
ALTER TABLE boards RENAME COLUMN owner_id TO created_by;
ALTER TABLE boards RENAME COLUMN team_id TO owner_team_id;
-- The creator is information, not authority: a team board must not disappear with its creator.
ALTER TABLE boards ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE boards DROP CONSTRAINT boards_owner_id_fkey;
ALTER TABLE boards ADD CONSTRAINT boards_created_by_fkey FOREIGN KEY (created_by) REFERENCES users ON DELETE SET NULL;
ALTER TABLE boards ADD COLUMN owner_user_id uuid REFERENCES users ON DELETE CASCADE;
UPDATE boards SET owner_user_id = created_by WHERE owner_team_id IS NULL;
ALTER TABLE boards ADD CONSTRAINT boards_one_owner CHECK ((owner_user_id IS NULL) <> (owner_team_id IS NULL));
ALTER INDEX boards_team_id_idx RENAME TO boards_owner_team_id_idx;
ALTER INDEX boards_owner_id_idx RENAME TO boards_created_by_idx;
CREATE INDEX boards_owner_user_id_idx ON boards (owner_user_id);

ALTER TABLE boards DROP CONSTRAINT boards_visibility_check;
UPDATE boards SET visibility = CASE visibility WHEN 'public' THEN 'world' ELSE 'members' END;
ALTER TABLE boards
    ALTER COLUMN visibility SET DEFAULT 'members',
    ADD CONSTRAINT boards_visibility_check CHECK (visibility IN ('members', 'instance', 'world'));

ALTER TABLE board_members DROP CONSTRAINT board_members_role_check;
UPDATE board_members SET role = CASE role WHEN 'observer' THEN 'viewer' ELSE 'editor' END;
ALTER TABLE board_members ADD CONSTRAINT board_members_role_check CHECK (role IN ('editor', 'viewer'));
-- The owner is a member without a row of their own.
DELETE FROM board_members bm USING boards b WHERE b.id = bm.board_id AND b.owner_user_id = bm.user_id;

CREATE TABLE board_member_teams (
    board_id uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    team_id  uuid NOT NULL REFERENCES teams ON DELETE CASCADE,
    role     text NOT NULL CHECK (role IN ('editor', 'viewer')),
    PRIMARY KEY (board_id, team_id)
);
CREATE INDEX board_member_teams_team_id_idx ON board_member_teams (team_id);

-- The one place that decides what a user may do on a board; every permission check, list and
-- notification query asks it (the Go side is boardRoleOf in pkg/api/permissions.go). The user
-- is NULL for logged-out visitors. Levels, the strongest source wins:
--   0 none   1 reader (reads an instance or world board without being a member)
--   2 viewer 3 editor 4 owner (the owning account, or an owner or admin of the owning team)
-- +goose StatementBegin
CREATE FUNCTION board_access_level(p_board uuid, p_user uuid) RETURNS integer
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

-- +goose Down
-- Lossy: gives the old model what the new one granted, so that nobody loses access by a rollback and
-- nobody gains any: the rows are the effective access of every person (owner, editor and viewer
-- become board admin, member and observer, also through the owning team and member teams), merged
-- with the explicit rows by the strongest role. A creator who has no access gets nothing: the
-- creator is never taken for an owner. instance has no old equivalent and becomes closed.
ALTER TABLE board_members DROP CONSTRAINT board_members_role_check;
UPDATE board_members SET role = CASE role WHEN 'viewer' THEN 'observer' ELSE 'member' END;
ALTER TABLE board_members ADD CONSTRAINT board_members_role_check CHECK (role IN ('admin', 'member', 'observer'));
INSERT INTO board_members (board_id, user_id, role)
SELECT g.board_id, g.user_id, CASE g.level WHEN 4 THEN 'admin' WHEN 3 THEN 'member' ELSE 'observer' END
FROM (
    SELECT c.board_id, c.user_id, board_access_level(c.board_id, c.user_id) AS level
    FROM (
        SELECT id AS board_id, owner_user_id AS user_id FROM boards WHERE owner_user_id IS NOT NULL
        UNION SELECT board_id, user_id FROM board_members
        UNION SELECT b.id, tm.user_id FROM boards b JOIN team_members tm ON tm.team_id = b.owner_team_id
        UNION SELECT bt.board_id, tm.user_id FROM board_member_teams bt JOIN team_members tm ON tm.team_id = bt.team_id
    ) c
) g
WHERE g.level >= 2
ON CONFLICT (board_id, user_id) DO UPDATE SET role = CASE
    WHEN board_members.role = 'admin' OR EXCLUDED.role = 'admin' THEN 'admin'
    WHEN board_members.role = 'member' OR EXCLUDED.role = 'member' THEN 'member'
    ELSE 'observer' END;

-- The old owner_id is only a label (the personal owner, or whoever made a team board): it gives
-- no access, which the rows above carry. A board whose creator is gone is labelled with somebody
-- who has at least that access already: the strongest member, else the oldest active instance
-- admin; with neither, the rollback stops and names the board.
UPDATE boards SET created_by = owner_user_id WHERE owner_user_id IS NOT NULL;
-- +goose StatementBegin
DO $$
DECLARE
    orphan record;
    label uuid;
BEGIN
    FOR orphan IN SELECT id, title FROM boards WHERE created_by IS NULL LOOP
        SELECT user_id INTO label FROM board_members WHERE board_id = orphan.id
        ORDER BY CASE role WHEN 'admin' THEN 0 WHEN 'member' THEN 1 ELSE 2 END, user_id LIMIT 1;
        IF label IS NULL THEN
            SELECT id INTO label FROM users WHERE is_admin AND NOT deactivated ORDER BY created_at, id LIMIT 1;
        END IF;
        IF label IS NULL THEN
            RAISE EXCEPTION 'cannot roll back: the board "%" (%) has no creator and no member, and there is no active instance admin to label it with', orphan.title, orphan.id;
        END IF;
        UPDATE boards SET created_by = label WHERE id = orphan.id;
    END LOOP;
END $$;
-- +goose StatementEnd

DROP FUNCTION board_access_level(uuid, uuid);
DROP TABLE board_member_teams;

ALTER TABLE boards DROP CONSTRAINT boards_visibility_check;
UPDATE boards SET visibility = CASE
    WHEN visibility = 'world' THEN 'public'
    WHEN owner_team_id IS NOT NULL THEN 'team'
    ELSE 'private' END;
ALTER TABLE boards
    ALTER COLUMN visibility SET DEFAULT 'private',
    ADD CONSTRAINT boards_visibility_check CHECK (visibility IN ('private', 'team', 'public'));
DROP INDEX boards_owner_user_id_idx;
ALTER INDEX boards_created_by_idx RENAME TO boards_owner_id_idx;
ALTER INDEX boards_owner_team_id_idx RENAME TO boards_team_id_idx;
ALTER TABLE boards DROP CONSTRAINT boards_one_owner;
ALTER TABLE boards DROP COLUMN owner_user_id;
ALTER TABLE boards RENAME COLUMN owner_team_id TO team_id;
ALTER TABLE boards RENAME COLUMN created_by TO owner_id;
ALTER TABLE boards ALTER COLUMN owner_id SET NOT NULL;
ALTER TABLE boards DROP CONSTRAINT boards_created_by_fkey;
ALTER TABLE boards ADD CONSTRAINT boards_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users ON DELETE CASCADE;
