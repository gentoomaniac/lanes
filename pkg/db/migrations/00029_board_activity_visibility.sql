-- +goose Up
-- Who sees a board's recorded changes besides its owner (docs/design.md, "Board activity view"):
-- one switch per role below the owner. Editors see them by default, as before.
ALTER TABLE boards
    ADD COLUMN activity_editors boolean NOT NULL DEFAULT true,
    ADD COLUMN activity_viewers boolean NOT NULL DEFAULT false,
    ADD COLUMN activity_readers boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE boards DROP COLUMN activity_readers, DROP COLUMN activity_viewers, DROP COLUMN activity_editors;
