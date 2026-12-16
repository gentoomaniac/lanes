-- +goose Up
-- A file added from a comment box belongs to that comment (comment_id) and goes with it. It is
-- uploaded before the comment exists, as a draft of the card: is_draft marks one that no comment
-- has claimed yet; the server deletes drafts (and their files) after a day.
-- Card attachments are the rows with neither.
ALTER TABLE attachments
    ADD COLUMN comment_id uuid REFERENCES comments ON DELETE CASCADE,
    ADD COLUMN is_draft boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT attachments_draft_unbound CHECK (NOT is_draft OR comment_id IS NULL);
CREATE INDEX attachments_comment_id_idx ON attachments (comment_id) WHERE comment_id IS NOT NULL;
CREATE INDEX attachments_drafts_idx ON attachments (created_at) WHERE is_draft;

-- +goose Down
-- Drafts would become ordinary card attachments (readable by the whole board) without is_draft,
-- so they go. Their files stay in the store as orphans, which `lanes files --delete` removes.
DELETE FROM attachments WHERE is_draft;
DROP INDEX attachments_drafts_idx;
DROP INDEX attachments_comment_id_idx;
ALTER TABLE attachments DROP COLUMN is_draft, DROP COLUMN comment_id;
