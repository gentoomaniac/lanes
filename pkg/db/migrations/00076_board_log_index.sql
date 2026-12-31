-- +goose Up
-- The board log (GET /api/boards/{id}/log) reads the rows of a board whose kind is a structural
-- change, newest first. A board with many comments would make it scan them all; this index holds
-- only the log's kinds, in the order of the page (created_at, then id, newest first), so the page
-- is an ordered index scan with no sort (checked with EXPLAIN). The list is boardLogKinds in
-- pkg/api/board_log_kinds.go, and a test keeps the two equal.
CREATE INDEX activity_board_log_idx ON activity (board_id, created_at DESC, id DESC) WHERE kind IN (
    'admin_joined',
    'admin_transferred',
    'admin_visibility',
    'automation_changed',
    'board_activity_visibility_changed',
    'board_archived',
    'board_created_from_template',
    'board_imported',
    'board_member_added',
    'board_member_removed',
    'board_member_role_changed',
    'board_renamed',
    'board_restored',
    'board_slug_changed',
    'board_team_added',
    'board_team_removed',
    'board_team_role_changed',
    'board_theme_changed',
    'board_transferred',
    'board_visibility_changed',
    'card_added_from_inbox',
    'card_archived',
    'card_created',
    'card_deleted',
    'card_left_board',
    'card_moved_board',
    'card_restored',
    'label_changed',
    'label_created',
    'label_deleted',
    'list_archived',
    'list_created',
    'list_deleted',
    'list_done_changed',
    'list_moved',
    'list_renamed',
    'list_restored'
);

-- +goose Down
DROP INDEX activity_board_log_idx;
