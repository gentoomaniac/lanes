-- +goose Up
-- The calendar and table views list cards by due date range across boards, done ones included
-- (cards_due_idx leaves those out). Used by listWorkspaceCards (pkg/api/workspace_cards.go) when due_from or
-- due_to is given.
CREATE INDEX cards_due_range_idx ON cards (due_at) WHERE due_at IS NOT NULL AND NOT archived;

-- +goose Down
DROP INDEX cards_due_range_idx;
