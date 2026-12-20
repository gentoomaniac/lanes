-- +goose Up
-- The boards a user can see, found from the user's side: the owned boards, the boards of the
-- user's teams, the explicit memberships, the member teams and, for readers, the boards that are
-- visible to everybody. board_access_level(board, user) asked of every board is a scan of all
-- boards with several lookups per row; this lists the same boards and levels from the indexes of
-- the user's own rows (see "Permissions" in docs/design.md). It must answer exactly what
-- board_access_level answers for every board, with level at least p_min_level (1 or more); a
-- test compares the two. The user is NULL for logged-out visitors, who only see world boards.
-- A board of kind 'inbox' is in no listing, as in board_access_level.
-- +goose StatementBegin
CREATE FUNCTION accessible_boards(p_user uuid, p_min_level integer) RETURNS TABLE (board_id uuid, level integer)
LANGUAGE sql STABLE AS $$
    SELECT candidates.board_id, max(candidates.level)::integer
    FROM (
        SELECT id AS board_id, 4 AS level FROM boards WHERE owner_user_id = p_user
        UNION ALL
        SELECT b.id, CASE WHEN tm.role IN ('owner', 'admin') THEN 4 ELSE 3 END
        FROM team_members tm JOIN boards b ON b.owner_team_id = tm.team_id
        WHERE tm.user_id = p_user
        UNION ALL
        SELECT bm.board_id, CASE bm.role WHEN 'editor' THEN 3 ELSE 2 END
        FROM board_members bm WHERE bm.user_id = p_user
        UNION ALL
        SELECT bt.board_id, CASE bt.role WHEN 'editor' THEN 3 ELSE 2 END
        FROM team_members tm JOIN board_member_teams bt ON bt.team_id = tm.team_id
        WHERE tm.user_id = p_user
        UNION ALL
        SELECT id, 1 FROM boards
        WHERE p_min_level <= 1 AND (visibility = 'world' OR (visibility = 'instance' AND p_user IS NOT NULL))
    ) candidates
    JOIN boards b ON b.id = candidates.board_id AND b.kind <> 'inbox'
    GROUP BY candidates.board_id
    HAVING max(candidates.level) >= p_min_level
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION accessible_boards(uuid, integer);
