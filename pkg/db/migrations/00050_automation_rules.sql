-- +goose Up
-- List automation: a list may have several rules, run in order. A rule gets an id of its own and
-- the actions refer to it instead of to the list. See "List automation" in docs/design.md.

ALTER TABLE list_automations ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid();
-- Every list's one rule becomes its first; the default only fills the existing rows.
ALTER TABLE list_automations ADD COLUMN position integer NOT NULL DEFAULT 0;
ALTER TABLE list_automations ALTER COLUMN position DROP DEFAULT;

ALTER TABLE list_automation_actions ADD COLUMN rule_id uuid;
UPDATE list_automation_actions x SET rule_id = a.id FROM list_automations a WHERE a.list_id = x.list_id;
ALTER TABLE list_automation_actions ALTER COLUMN rule_id SET NOT NULL;
-- This also drops the column's foreign key to the primary key that is replaced below, and its
-- UNIQUE (list_id, position).
ALTER TABLE list_automation_actions DROP COLUMN list_id;

ALTER TABLE list_automations DROP CONSTRAINT list_automations_pkey;
ALTER TABLE list_automations ADD CONSTRAINT list_automations_pkey PRIMARY KEY (id);
-- Deferrable (and initially immediate: checked at the end of each statement) so that one UPDATE
-- can swap the positions of rules.
ALTER TABLE list_automations ADD CONSTRAINT list_automations_list_id_position_key UNIQUE (list_id, position) DEFERRABLE;

ALTER TABLE list_automation_actions ADD CONSTRAINT list_automation_actions_rule_id_fkey
    FOREIGN KEY (rule_id) REFERENCES list_automations (id) ON DELETE CASCADE;
ALTER TABLE list_automation_actions ADD CONSTRAINT list_automation_actions_rule_id_position_key UNIQUE (rule_id, position);

-- +goose Down
-- Lossy: a list keeps one rule, the first by position among those that have actions (the first of
-- all when none has). The positions may have gaps, so it is not "the rule at position 0".
DELETE FROM list_automations a WHERE a.id <> (
    SELECT b.id FROM list_automations b WHERE b.list_id = a.list_id
    ORDER BY NOT EXISTS (SELECT 1 FROM list_automation_actions x WHERE x.rule_id = b.id), b.position, b.id LIMIT 1);

ALTER TABLE list_automation_actions ADD COLUMN list_id uuid;
UPDATE list_automation_actions x SET list_id = a.list_id FROM list_automations a WHERE a.id = x.rule_id;
ALTER TABLE list_automation_actions ALTER COLUMN list_id SET NOT NULL;
-- This also drops the foreign key to the rule's id and UNIQUE (rule_id, position).
ALTER TABLE list_automation_actions DROP COLUMN rule_id;

-- Dropping the id takes its primary key with it, dropping the position its unique constraint.
ALTER TABLE list_automations DROP COLUMN id;
ALTER TABLE list_automations DROP COLUMN position;
ALTER TABLE list_automations ADD CONSTRAINT list_automations_pkey PRIMARY KEY (list_id);

ALTER TABLE list_automation_actions ADD CONSTRAINT list_automation_actions_list_id_fkey
    FOREIGN KEY (list_id) REFERENCES list_automations ON DELETE CASCADE;
ALTER TABLE list_automation_actions ADD CONSTRAINT list_automation_actions_list_id_position_key UNIQUE (list_id, position);
