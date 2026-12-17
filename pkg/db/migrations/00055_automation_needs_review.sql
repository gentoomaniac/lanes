-- +goose Up
-- On a team board automation belongs to the team and is never paused for a person (see "Team-owned
-- automation" in docs/design.md). A rule or clean-up that was paused when it became the team's must
-- not wake up with the update, so it is flagged: a run skips a flagged row, and the next save of an
-- editor clears the flag.
ALTER TABLE list_automations ADD COLUMN needs_review boolean NOT NULL DEFAULT false;
ALTER TABLE list_cleanups ADD COLUMN needs_review boolean NOT NULL DEFAULT false;

-- Paused as it is decided today: the last saver is deactivated or below editor (level 3) on the
-- board. Only the rows of team boards matter; a personal row is paused by the same test at run time.
UPDATE list_automations a SET needs_review = true
FROM lists l, boards b, users u
WHERE l.id = a.list_id AND b.id = l.board_id AND b.owner_team_id IS NOT NULL AND u.id = a.updated_by
  AND (u.deactivated OR board_access_level(b.id, a.updated_by) < 3);
UPDATE list_cleanups k SET needs_review = true
FROM lists l, boards b, users u
WHERE l.id = k.list_id AND b.id = l.board_id AND b.owner_team_id IS NOT NULL AND u.id = k.updated_by
  AND (u.deactivated OR board_access_level(b.id, k.updated_by) < 3);

-- +goose Down
ALTER TABLE list_cleanups DROP COLUMN needs_review;
ALTER TABLE list_automations DROP COLUMN needs_review;
