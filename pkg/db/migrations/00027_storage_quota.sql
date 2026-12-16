-- +goose Up
-- Storage quota per user (docs/design.md, "Storage quota"): the limit in MiB that overrides the
-- server setting storage_limit_mb for this user. NULL follows the server setting, 0 is unlimited.
ALTER TABLE users ADD COLUMN storage_limit_mb integer CHECK (storage_limit_mb >= 0);

-- The usage of a user is the sum over what they uploaded.
CREATE INDEX attachments_uploaded_by_idx ON attachments (uploaded_by);
CREATE INDEX background_photos_uploaded_by_idx ON background_photos (uploaded_by);

-- +goose Down
DROP INDEX background_photos_uploaded_by_idx;
DROP INDEX attachments_uploaded_by_idx;
ALTER TABLE users DROP COLUMN storage_limit_mb;
