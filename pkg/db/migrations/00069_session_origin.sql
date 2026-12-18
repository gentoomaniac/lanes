-- +goose Up
-- What the person sees on their sessions list (see "Sessions: manage your devices" in
-- docs/design.md): the device label and address of the sign-in, how it signed in, and when and
-- from where the session was last used. Old rows keep the empty values; the page shows them as an
-- unknown device.
ALTER TABLE sessions
    ADD COLUMN device       text NOT NULL DEFAULT '',
    ADD COLUMN created_ip   text NOT NULL DEFAULT '',
    ADD COLUMN auth_method  text NOT NULL DEFAULT '',
    ADD COLUMN last_used_at timestamptz,
    ADD COLUMN last_ip      text NOT NULL DEFAULT '';

-- A push subscription made from a session ends with it. Rows from before have no session.
ALTER TABLE push_subscriptions
    ADD COLUMN session_id uuid REFERENCES sessions (id) ON DELETE CASCADE;
CREATE INDEX push_subscriptions_session_id ON push_subscriptions (session_id);

-- +goose Down
DROP INDEX push_subscriptions_session_id;
ALTER TABLE push_subscriptions DROP COLUMN session_id;
ALTER TABLE sessions
    DROP COLUMN last_ip,
    DROP COLUMN last_used_at,
    DROP COLUMN auth_method,
    DROP COLUMN created_ip,
    DROP COLUMN device;
