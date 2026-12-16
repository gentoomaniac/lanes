-- +goose Up
-- A file that its uploader cleans up from the Storage page stays as a tombstone: the row keeps
-- the name and type, so that the comment, message or card shows "Deleted file" where the file
-- was, but the stored file is gone (storage_key NULL) and the row counts for no bytes (the
-- storage quota sums size_bytes).
ALTER TABLE attachments
    ADD COLUMN deleted_at timestamptz,
    ALTER COLUMN storage_key DROP NOT NULL,
    ADD CONSTRAINT attachments_tombstone_has_no_file CHECK ((deleted_at IS NULL) = (storage_key IS NOT NULL) AND (deleted_at IS NULL OR size_bytes = 0));
ALTER TABLE chat_files
    ADD COLUMN deleted_at timestamptz,
    ALTER COLUMN storage_key DROP NOT NULL,
    ADD CONSTRAINT chat_files_tombstone_has_no_file CHECK ((deleted_at IS NULL) = (storage_key IS NOT NULL) AND (deleted_at IS NULL OR size_bytes = 0));

-- +goose Down
DELETE FROM attachments WHERE deleted_at IS NOT NULL;
DELETE FROM chat_files WHERE deleted_at IS NOT NULL;
ALTER TABLE attachments DROP CONSTRAINT attachments_tombstone_has_no_file, DROP COLUMN deleted_at, ALTER COLUMN storage_key SET NOT NULL;
ALTER TABLE chat_files DROP CONSTRAINT chat_files_tombstone_has_no_file, DROP COLUMN deleted_at, ALTER COLUMN storage_key SET NOT NULL;
