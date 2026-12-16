-- +goose Up
-- Background photos are a library of the board's owner (an account or a team), not files of one
-- board: every board of that owner can use them (see "Board photos" in docs/design.md). A board
-- refers to one with boards.background = 'image:<id>'. Two rows may share a file (storage_key)
-- after a board was transferred; the file goes when the last row does.
CREATE TABLE background_photos (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_user_id uuid REFERENCES users ON DELETE CASCADE,
    owner_team_id uuid REFERENCES teams ON DELETE CASCADE,
    filename      text NOT NULL,
    content_type  text NOT NULL,
    size_bytes    bigint NOT NULL,
    storage_key   text NOT NULL,
    uploaded_by   uuid REFERENCES users ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT background_photos_one_owner CHECK ((owner_user_id IS NULL) <> (owner_team_id IS NULL))
);
CREATE INDEX background_photos_owner_user_id_idx ON background_photos (owner_user_id);
CREATE INDEX background_photos_owner_team_id_idx ON background_photos (owner_team_id);
CREATE INDEX background_photos_storage_key_idx ON background_photos (storage_key);
-- Finds the boards that use a photo.
CREATE INDEX boards_background_idx ON boards (background);

-- The card-less attachments were board photos. They keep their ids, so that the backgrounds that
-- refer to them stay valid.
INSERT INTO background_photos (id, owner_user_id, owner_team_id, filename, content_type, size_bytes, storage_key, uploaded_by, created_at)
SELECT a.id, b.owner_user_id, b.owner_team_id, a.filename, a.content_type, a.size_bytes, a.storage_key, a.uploaded_by, a.created_at
FROM attachments a JOIN boards b ON b.id = a.board_id
WHERE a.card_id IS NULL;
DELETE FROM attachments WHERE card_id IS NULL;
ALTER TABLE attachments ALTER COLUMN card_id SET NOT NULL;

-- +goose Down
-- Lossy: every board that uses a photo gets an attachment of its own for it (the old model had one
-- photo per board and no library); photos that no board uses are dropped, and their files stay
-- behind. Boards that shared a photo now share its file: deleting one of those photos deletes
-- the file of the others too.
ALTER TABLE attachments ALTER COLUMN card_id DROP NOT NULL;
WITH moved AS (
    INSERT INTO attachments (board_id, card_id, filename, content_type, size_bytes, storage_key, uploaded_by, created_at)
    SELECT b.id, NULL, p.filename, p.content_type, p.size_bytes, p.storage_key, p.uploaded_by, p.created_at
    FROM boards b JOIN background_photos p ON b.background = 'image:' || p.id::text
    RETURNING id, board_id
)
UPDATE boards SET background = 'image:' || moved.id FROM moved WHERE moved.board_id = boards.id;
DROP INDEX boards_background_idx;
DROP TABLE background_photos;
