-- +goose Up
-- Two-step verification of the password login (see "Two-step verification" in docs/design.md).
-- user_two_factor holds the TOTP secret of a user, sealed with AES-GCM (never plain text), and the
-- step of the last accepted code, so that a code cannot be used twice. A row with enabled_at NULL
-- is an enrolment in progress and does nothing to the login.
CREATE TABLE user_two_factor (
    user_id        uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret         bytea NOT NULL,
    last_used_step bigint NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now(),
    enabled_at     timestamptz
);

-- The recovery codes: the SHA-256 of each code, single use.
CREATE TABLE two_factor_recovery_codes (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  bytea NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, code_hash)
);

-- The half-logged-in state between the right password and the code. The browser holds the random
-- cookie value, the table its hash. It authenticates nothing but the second step.
CREATE TABLE login_challenges (
    cookie_hash bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    attempts    integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL
);
CREATE INDEX login_challenges_user_id ON login_challenges (user_id);
CREATE INDEX login_challenges_expires_at ON login_challenges (expires_at);

-- When the login of the session passed the second step (or the session was made by enrolling).
ALTER TABLE sessions ADD COLUMN second_factor_at timestamptz;
-- A provider link that was authorised with a code.
ALTER TABLE oidc_logins ADD COLUMN factor_checked_at timestamptz;

-- +goose Down
ALTER TABLE oidc_logins DROP COLUMN factor_checked_at;
ALTER TABLE sessions DROP COLUMN second_factor_at;
DROP TABLE login_challenges;
DROP TABLE two_factor_recovery_codes;
DROP TABLE user_two_factor;
