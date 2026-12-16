-- +goose Up
-- A session's secret rotates (when sudo mode opens), so something that belongs to one login
-- session needs an id that does not change. A link or re-authentication at an external provider
-- is bound to the session that started it: when that session ends, the pending login goes with
-- it, and a callback in a later session of the same account is refused.
ALTER TABLE sessions ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;

-- Pending links and re-authentications have no session to belong to now; they live minutes.
DELETE FROM oidc_logins WHERE purpose <> 'login';
ALTER TABLE oidc_logins ADD COLUMN session_id uuid REFERENCES sessions (id) ON DELETE CASCADE;
ALTER TABLE oidc_logins ADD CHECK ((purpose = 'login') = (session_id IS NULL));

-- +goose Down
-- Lossy: the pending links and re-authentications the Up deleted (they lived minutes) stay gone.
ALTER TABLE oidc_logins DROP COLUMN session_id;
ALTER TABLE sessions DROP COLUMN id;
