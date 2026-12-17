-- +goose Up
-- The groups that the login of an SSO session carried (see "Group claims" in docs/design.md): the
-- admin's own groups feed the suggestions of the mapping form. NULL when the claim was not read
-- (the groups claim is off or the claim was unreadable). The column goes with the session.
ALTER TABLE session_oidc ADD COLUMN groups text[];

-- +goose Down
ALTER TABLE session_oidc DROP COLUMN groups;
