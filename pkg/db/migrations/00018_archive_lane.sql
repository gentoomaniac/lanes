-- +goose Up
-- Whether the board shows its "Archive" lane (see "Archive" in docs/design.md); one setting for
-- everybody on the board.
ALTER TABLE boards ADD COLUMN show_archive_lane boolean NOT NULL DEFAULT false;

-- Finds when and by whom a card was archived last, for the archive lane and panel.
CREATE INDEX activity_card_archived_idx ON activity (card_id, created_at DESC, id DESC) WHERE kind = 'card_archived';

-- +goose Down
DROP INDEX activity_card_archived_idx;
ALTER TABLE boards DROP COLUMN show_archive_lane;
