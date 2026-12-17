-- +goose Up
-- Two authors per rule and clean-up: created_by saved it first and never changes, updated_by (what
-- set_by was) saved it last. On a personal board updated_by is the account the automation runs as,
-- on a team board neither column grants anything. See "Team-owned automation" in docs/design.md.

ALTER TABLE list_automations RENAME COLUMN set_by TO updated_by;
ALTER TABLE list_automations RENAME CONSTRAINT list_automations_set_by_fkey TO list_automations_updated_by_fkey;
ALTER INDEX list_automations_set_by_idx RENAME TO list_automations_updated_by_idx;
ALTER TABLE list_cleanups RENAME COLUMN set_by TO updated_by;
ALTER TABLE list_cleanups RENAME CONSTRAINT list_cleanups_set_by_fkey TO list_cleanups_updated_by_fkey;
ALTER INDEX list_cleanups_set_by_idx RENAME TO list_cleanups_updated_by_idx;

-- Who saved a rule first was never stored; the last saver is the best true statement the data allows.
ALTER TABLE list_automations ADD COLUMN created_by uuid;
UPDATE list_automations SET created_by = updated_by;
ALTER TABLE list_automations ALTER COLUMN created_by SET NOT NULL;
ALTER TABLE list_automations ADD CONSTRAINT list_automations_created_by_fkey FOREIGN KEY (created_by) REFERENCES users ON DELETE CASCADE;
ALTER TABLE list_cleanups ADD COLUMN created_by uuid;
UPDATE list_cleanups SET created_by = updated_by;
ALTER TABLE list_cleanups ALTER COLUMN created_by SET NOT NULL;
ALTER TABLE list_cleanups ADD CONSTRAINT list_cleanups_created_by_fkey FOREIGN KEY (created_by) REFERENCES users ON DELETE CASCADE;

-- +goose Down
ALTER TABLE list_cleanups DROP COLUMN created_by;
ALTER INDEX list_cleanups_updated_by_idx RENAME TO list_cleanups_set_by_idx;
ALTER TABLE list_cleanups RENAME CONSTRAINT list_cleanups_updated_by_fkey TO list_cleanups_set_by_fkey;
ALTER TABLE list_cleanups RENAME COLUMN updated_by TO set_by;
ALTER TABLE list_automations DROP COLUMN created_by;
ALTER INDEX list_automations_updated_by_idx RENAME TO list_automations_set_by_idx;
ALTER TABLE list_automations RENAME CONSTRAINT list_automations_updated_by_fkey TO list_automations_set_by_fkey;
ALTER TABLE list_automations RENAME COLUMN updated_by TO set_by;
