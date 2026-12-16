-- +goose Up
-- Files and pasted images of chat messages. A table of its own, because attachments belong to a
-- board and a card (both NOT NULL) and a team channel has neither.
--
-- A file is uploaded before its message exists: with message_id NULL it is a draft of the
-- uploader in that channel, and the server deletes drafts (and their files) after a day.
-- Soft-deleting a message deletes its rows by hand (the message row stays); deleting the
-- message row, the channel or the uploader cascades.
CREATE TABLE chat_files (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    channel_id   uuid NOT NULL REFERENCES chat_channels ON DELETE CASCADE,
    message_id   uuid REFERENCES chat_messages ON DELETE CASCADE,
    filename     text NOT NULL,
    content_type text NOT NULL,
    size_bytes   bigint NOT NULL,
    storage_key  text NOT NULL,
    uploaded_by  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX chat_files_message_idx ON chat_files (message_id) WHERE message_id IS NOT NULL;
CREATE INDEX chat_files_drafts_idx ON chat_files (created_at) WHERE message_id IS NULL;
-- The storage quota sums the sizes of an uploader's files.
CREATE INDEX chat_files_uploaded_by_idx ON chat_files (uploaded_by);

-- +goose Down
-- The files stay in the store as orphans, which `lanes files --delete` removes.
DROP TABLE chat_files;
