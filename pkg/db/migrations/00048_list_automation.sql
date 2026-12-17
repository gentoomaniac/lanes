-- +goose Up
-- List automation: when a card is added to a list, run its actions with the rights of the person
-- who saved the rule last. See "List automation" in docs/design.md.

-- One rule per list. set_by is the account the actions run as; users are never deleted, the
-- cascade is only a backstop.
CREATE TABLE list_automations (
    list_id    uuid PRIMARY KEY REFERENCES lists ON DELETE CASCADE,
    set_by     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- The rule's actions in order. The references are foreign keys with a cascade, so that a rule
-- never names a list, label or person that is gone: the action goes with them.
CREATE TABLE list_automation_actions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    list_id        uuid NOT NULL REFERENCES list_automations ON DELETE CASCADE,
    position       integer NOT NULL,
    kind           text NOT NULL CHECK (kind IN (
        'move', 'copy', 'add_label', 'remove_label', 'add_member',
        'set_due', 'clear_due', 'complete_due', 'archive', 'set_marker', 'clear_marker')),
    target_list_id uuid REFERENCES lists ON DELETE CASCADE,
    label_id       uuid REFERENCES labels ON DELETE CASCADE,
    user_id        uuid REFERENCES users ON DELETE CASCADE,
    days           integer CHECK (days BETWEEN 0 AND 365),
    marker         text CHECK (octet_length(marker) <= 64),
    UNIQUE (list_id, position),
    -- Exactly the column of the kind is set, the kinds without a parameter have none.
    CHECK (
        CASE kind
            WHEN 'move' THEN target_list_id IS NOT NULL
            WHEN 'copy' THEN target_list_id IS NOT NULL
            WHEN 'add_label' THEN label_id IS NOT NULL
            WHEN 'remove_label' THEN label_id IS NOT NULL
            WHEN 'add_member' THEN user_id IS NOT NULL
            WHEN 'set_due' THEN days IS NOT NULL
            WHEN 'set_marker' THEN marker IS NOT NULL
            ELSE true
        END
        AND num_nonnulls(target_list_id, label_id, user_id, days, marker)
            = CASE WHEN kind IN ('clear_due', 'complete_due', 'archive', 'clear_marker') THEN 0 ELSE 1 END)
);
-- The cascades of deleting a list, a label or a person look the actions up by these.
CREATE INDEX list_automation_actions_target_list_idx ON list_automation_actions (target_list_id) WHERE target_list_id IS NOT NULL;
CREATE INDEX list_automation_actions_label_idx ON list_automation_actions (label_id) WHERE label_id IS NOT NULL;
CREATE INDEX list_automation_actions_user_idx ON list_automation_actions (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX list_automations_set_by_idx ON list_automations (set_by);

-- +goose Down
DROP TABLE list_automation_actions;
DROP TABLE list_automations;
