-- +goose Up
-- File contents live in the storage backend under storage_key. A NULL card_id marks a board
-- photo (boards.background = 'image:<id>').
CREATE TABLE attachments (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id     uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    card_id      uuid REFERENCES cards ON DELETE CASCADE,
    filename     text NOT NULL,
    content_type text NOT NULL,
    size_bytes   bigint NOT NULL,
    storage_key  text NOT NULL,
    uploaded_by  uuid REFERENCES users ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX attachments_card_id_idx ON attachments (card_id);
CREATE INDEX attachments_board_id_idx ON attachments (board_id);

ALTER TABLE cards ADD COLUMN cover_attachment_id uuid REFERENCES attachments ON DELETE SET NULL;

-- +goose Down
ALTER TABLE cards DROP COLUMN cover_attachment_id;
DROP TABLE attachments;
