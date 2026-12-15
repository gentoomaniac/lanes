-- +goose Up
-- Instance-wide settings edited by instance admins. One row per setting; the value is JSON so
-- later settings (OIDC, SMTP, ...) need no schema change. Missing rows mean "use the default".
CREATE TABLE server_settings (
    key        text PRIMARY KEY,
    value      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES users ON DELETE SET NULL
);

-- +goose Down
DROP TABLE server_settings;
