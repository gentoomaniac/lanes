-- +goose Up
-- Logins through an external identity provider (OIDC). An identity is the provider's stable user
-- id (the `sub` claim) at one issuer, and never the email, which the provider's user can change.
-- The issuer is part of the key: when an admin points Lanes at another issuer, the links made
-- with the old one do not log anybody in at the new one. A user has at most one identity per
-- provider and issuer. `email` is only what the provider said at the last login, to show in the
-- profile.
CREATE TABLE external_identities (
    provider      text NOT NULL,
    issuer        text NOT NULL,
    subject       text NOT NULL,
    user_id       uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    email         text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, issuer, subject),
    UNIQUE (user_id, provider, issuer)
);

-- The state of a login that started at the provider and has not come back yet. The browser holds
-- the random cookie value, the table its hash and the secrets only the server may know (PKCE
-- verifier, nonce). A row is used once and expires after minutes. `purpose` is login, link (a
-- logged-in user adds an identity) or reauth (a logged-in user opens the sudo window by signing
-- in again); the last two are bound to the user of the session that started them. invite_hash
-- is the hash of the invite link a new account is made with. issuer and client_id are the
-- settings the login started with; a callback after they changed is refused.
CREATE TABLE oidc_logins (
    cookie_hash bytea PRIMARY KEY,
    provider    text NOT NULL,
    issuer      text NOT NULL,
    client_id   text NOT NULL,
    purpose     text NOT NULL CHECK (purpose IN ('login', 'link', 'reauth')),
    user_id     uuid REFERENCES users ON DELETE CASCADE,
    state       text NOT NULL,
    nonce       text NOT NULL,
    verifier    text NOT NULL,
    next_path   text NOT NULL,
    invite_hash bytea,
    expires_at  timestamptz NOT NULL,
    CHECK ((purpose = 'login') = (user_id IS NULL))
);

-- +goose Down
DROP TABLE oidc_logins;
DROP TABLE external_identities;
