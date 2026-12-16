-- +goose Up
-- The instance audit log (docs/design.md, "Instance audit log"): who did what, written in the
-- transaction of the action. actor_id is NULL for a visitor who is not logged in (a failed
-- login) and when the account is gone. address is the client address as the request log sees
-- it. target_id is text because targets are users, boards, teams, tokens and settings (whose id
-- is their key). details holds old and new values, never a secret.
CREATE TABLE audit_log (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at          timestamptz NOT NULL DEFAULT now(),
    actor_id    uuid REFERENCES users ON DELETE SET NULL,
    actor_kind  text NOT NULL CHECK (actor_kind IN ('person', 'bot', 'token', 'anonymous')),
    address     text NOT NULL DEFAULT '',
    kind        text NOT NULL,
    target_type text NOT NULL DEFAULT '',
    target_id   text NOT NULL DEFAULT '',
    details     jsonb NOT NULL DEFAULT '{}'
);

-- The list pages newest first by (at, id); each filter has an index with the same order. The
-- first one also serves the retention cleanup.
CREATE INDEX audit_log_at_idx ON audit_log (at DESC, id DESC);
CREATE INDEX audit_log_actor_idx ON audit_log (actor_id, at DESC, id DESC);
CREATE INDEX audit_log_kind_idx ON audit_log (kind text_pattern_ops, at DESC, id DESC);
CREATE INDEX audit_log_target_idx ON audit_log (target_type, target_id, at DESC, id DESC);

-- +goose Down
DROP TABLE audit_log;
