-- +goose Up
-- One row per push attempt result (and later per mail digest), for the admin numbers and the daily
-- cap of digests; no content. The cleanup job deletes rows after 90 days.
CREATE TABLE notification_deliveries (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users ON DELETE CASCADE,
    channel    text        NOT NULL CHECK (channel IN ('push', 'mail')),
    outcome    text        NOT NULL CHECK (outcome IN ('sent', 'failed', 'dropped')),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notification_deliveries_user_channel_created_idx ON notification_deliveries (user_id, channel, created_at);
CREATE INDEX notification_deliveries_created_idx ON notification_deliveries (created_at);

-- +goose Down
DROP TABLE notification_deliveries;
