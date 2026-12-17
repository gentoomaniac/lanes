-- +goose Up
-- List automation: a move or copy goes to the top or the bottom of its target list. See
-- "List automation" in docs/design.md. The column is called placement because position is the
-- order of the actions in this table.
-- The value check is named here: an inline column CHECK would take the name that the combined
-- check below must have.
ALTER TABLE list_automation_actions ADD COLUMN placement text
    CONSTRAINT list_automation_actions_placement_value_check CHECK (placement IN ('top', 'bottom'));
-- What moves and copies did before the column existed.
UPDATE list_automation_actions SET placement = 'bottom' WHERE kind IN ('move', 'copy');
-- Kept apart from the kind CHECK of 00048, which counts the parameter columns only.
ALTER TABLE list_automation_actions ADD CONSTRAINT list_automation_actions_placement_check
    CHECK ((kind IN ('move', 'copy')) = (placement IS NOT NULL));

-- +goose Down
ALTER TABLE list_automation_actions DROP CONSTRAINT list_automation_actions_placement_check;
ALTER TABLE list_automation_actions DROP COLUMN placement;
