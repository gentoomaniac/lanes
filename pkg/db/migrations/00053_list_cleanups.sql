-- +goose Up
-- The clean-up of a list: cards that have been in the list for N days are archived with the rights
-- of the person who saved it last. See "Clean-up after N days" in docs/design.md.

-- One per list. set_by is the account the sweep acts as; users are never deleted, the cascade is
-- only a backstop. condition and action have one value each on purpose: the table is open for more
-- (see the design), widening a CHECK is all the schema needs.
CREATE TABLE list_cleanups (
    list_id    uuid PRIMARY KEY REFERENCES lists ON DELETE CASCADE,
    set_by     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    condition  text NOT NULL CHECK (condition IN ('in_list')),
    days       integer NOT NULL CHECK (days BETWEEN 1 AND 365),
    action     text NOT NULL CHECK (action IN ('archive')),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- When the sweep last tried the board of this clean-up, whatever came of it: it asks the boards
    -- it asked longest ago first, so a board that is always blocked cannot keep the others waiting.
    last_attempt_at timestamptz
);
-- Deleting a person looks the clean-ups up by this.
CREATE INDEX list_cleanups_set_by_idx ON list_cleanups (set_by);

-- +goose Down
DROP TABLE list_cleanups;
