-- +goose Up
-- What a session that the generic OIDC provider created knows about its login at the provider (see
-- "Single logout and group claims" in docs/design.md). The row is written with the session and
-- only while a feature that needs it is on, and it goes with the session (logout, expiry, sign out
-- everywhere, deactivation, password reset).
CREATE TABLE session_oidc (
    session_id uuid PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    -- The issuer is stored: a changed issuer setting must never match or redirect old sessions.
    issuer text NOT NULL,
    subject text NOT NULL,
    -- The provider's own session, NULL when its ID token has no sid claim.
    sid text,
    -- When the ID token was issued.
    id_token_iat timestamptz NOT NULL,
    -- Kept only to be sent back as id_token_hint at logout, and only while oidc_rp_logout is on.
    id_token text,
    -- The epoch of session_oidc_epoch when id_token was written; a token of an older epoch is
    -- never used, whether or not it has been erased yet.
    id_token_epoch bigint,
    CHECK ((id_token IS NULL) = (id_token_epoch IS NULL))
);

-- One row. Every change of the effective value of oidc_rp_logout (the setting or the environment)
-- adds one to the epoch, under the provider's settings lock, and keeps the value it was made for.
CREATE TABLE session_oidc_epoch (
    is_only_row boolean PRIMARY KEY DEFAULT true CHECK (is_only_row),
    epoch bigint NOT NULL DEFAULT 0,
    is_rp_logout_on boolean NOT NULL DEFAULT false
);
INSERT INTO session_oidc_epoch DEFAULT VALUES;

-- +goose Down
DROP TABLE session_oidc_epoch;
DROP TABLE session_oidc;
