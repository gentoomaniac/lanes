-- +goose Up
-- board_access_level(board, user) gets the body of migration 51 unchanged, in PL/pgSQL. A SQL
-- function that is not inlined (this one has a UNION and an aggregate) is planned again at
-- every call site of every statement that uses it, about 1 ms, while running it takes 0.04 ms.
-- Asked from the event streams, that planning was the cost of each role check and channel
-- access check. A PL/pgSQL function keeps its plan for the life of the connection. The answer
-- is the same for every board and user; accessible_boards_test.go still compares the two.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION board_access_level(p_board uuid, p_user uuid) RETURNS integer
LANGUAGE plpgsql STABLE AS $$
BEGIN
    RETURN (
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
    );
END $$;
-- +goose StatementEnd

-- +goose Down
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
