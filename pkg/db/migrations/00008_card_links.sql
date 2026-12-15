-- +goose Up
-- board_id NULL: a global type (managed by instance admins), otherwise the type exists on that
-- board only. A symmetric type has one name, kept in both columns (is_symmetric, as SYMMETRIC is a
-- reserved word in Postgres). blocks_target: the card at the outward end has to be done before the
-- card at the inward end can go on.
CREATE TABLE link_types (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id      uuid REFERENCES boards ON DELETE CASCADE,
    outward_name  text NOT NULL,
    inward_name   text NOT NULL,
    is_symmetric  boolean NOT NULL DEFAULT false,
    blocks_target boolean NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT (is_symmetric AND blocks_target))
);
CREATE INDEX link_types_board_idx ON link_types (board_id);

-- One row serves both directions: from_card_id is the outward end. Symmetric links keep the
-- smaller card id in from_card_id (the API sorts), so A-B and B-A cannot both exist.
CREATE TABLE card_links (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    from_card_id uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    to_card_id   uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    link_type_id uuid NOT NULL REFERENCES link_types,
    created_by   uuid REFERENCES users ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (from_card_id, to_card_id, link_type_id),
    CHECK (from_card_id <> to_card_id)
);
CREATE INDEX card_links_to_idx ON card_links (to_card_id);
CREATE INDEX card_links_type_idx ON card_links (link_type_id);

ALTER TABLE lists ADD COLUMN is_done boolean NOT NULL DEFAULT false;

INSERT INTO link_types (outward_name, inward_name, is_symmetric, blocks_target) VALUES
    ('blocks', 'is blocked by', false, true),
    ('relates to', 'relates to', true, false),
    ('is parent of', 'is sub-task of', false, false);

-- +goose Down
ALTER TABLE lists DROP COLUMN is_done;
DROP TABLE card_links, link_types;
