-- +goose Up
-- Instance admin from the groups claim of the OIDC provider (see "Group claims" in
-- docs/design.md). The flag marks an admin right that a login's group sync gave and that only a
-- sync (or the switch being turned off) takes away; a right set by hand has it false. Nothing
-- writes it while oidc_groups_grant_admin is off.
ALTER TABLE users
    ADD COLUMN admin_from_groups boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT users_admin_from_groups_is_admin CHECK (is_admin OR NOT admin_from_groups);

-- Goes up whenever the person's group-given right ends (whatever ends it), so that no session
-- stamped before that is an admin session again if a later login gives the right anew.
ALTER TABLE users ADD COLUMN admin_grant_generation bigint NOT NULL DEFAULT 0;

-- +goose StatementBegin
CREATE FUNCTION admin_grant_ended() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.admin_grant_generation = OLD.admin_grant_generation + 1;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_admin_grant_ended BEFORE UPDATE OF admin_from_groups, is_admin ON users
    FOR EACH ROW WHEN (OLD.admin_from_groups AND (NOT NEW.admin_from_groups OR NOT NEW.is_admin))
    EXECUTE FUNCTION admin_grant_ended();

-- A session is an admin session of a group-given admin only when its login was what gave or kept
-- the right: admin_generation is the generation of oidc_admin_config that login was made under,
-- NULL for every other session, and admin_user_generation is the person's admin_grant_generation at
-- that login. A session of an older generation of either kind, or of none, is no admin session.
ALTER TABLE session_oidc ADD COLUMN admin_generation bigint, ADD COLUMN admin_user_generation bigint;

-- One row. The generation goes up whenever something that made the admin sessions admin sessions
-- ends: the admin switch going off, a change of the admin mappings, the claim being emptied, a
-- change of the issuer or of whether the provider works at all (issuer and is_enabled are what
-- the generation was last made for, so a change by the environment at a start is seen too).
CREATE TABLE oidc_admin_config (
    is_only_row boolean PRIMARY KEY DEFAULT true CHECK (is_only_row),
    generation bigint NOT NULL DEFAULT 0,
    issuer text NOT NULL DEFAULT '',
    is_enabled boolean NOT NULL DEFAULT false
);
INSERT INTO oidc_admin_config DEFAULT VALUES;

-- +goose Down
-- The older application knows no provenance: a right that a group gave would become a permanent one.
UPDATE users SET is_admin = false, admin_from_groups = false WHERE admin_from_groups;
DROP TABLE oidc_admin_config;
ALTER TABLE session_oidc DROP COLUMN admin_generation, DROP COLUMN admin_user_generation;
DROP TRIGGER users_admin_grant_ended ON users;
DROP FUNCTION admin_grant_ended();
ALTER TABLE users DROP COLUMN admin_grant_generation;
ALTER TABLE users
    DROP CONSTRAINT users_admin_from_groups_is_admin,
    DROP COLUMN admin_from_groups;
