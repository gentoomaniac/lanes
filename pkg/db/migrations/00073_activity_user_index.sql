-- +goose Up
-- "My activity" (GET /api/me/activity) reads the rows of one user, or of the bots the user
-- manages, newest first, a page at a time. Without an index on user_id that was a scan of every
-- activity row, which grows with the history; this index gives the rows of a user already in
-- the order of the page and the cursor (created_at, id).
CREATE INDEX activity_user_created_idx ON activity (user_id, created_at DESC, id DESC);

-- +goose Down
DROP INDEX activity_user_created_idx;
