-- +goose Up
-- Team membership from the groups claim of the OIDC provider (see "Group claims" in
-- docs/design.md). Nothing here is written while oidc_groups_claim is empty.

-- A flagged row was made by a login's group sync (and is the only kind the sync ever changes or
-- removes). oidc_kept says that the sync wanted to remove or demote the row and could not,
-- because its member is the team's last owner; it keeps that audit row from repeating.
ALTER TABLE team_members
    ADD COLUMN oidc_granted boolean NOT NULL DEFAULT false,
    ADD COLUMN oidc_kept boolean NOT NULL DEFAULT false;

-- A group name maps to a team and a role, or (from the admin switch) to instance admin, which has
-- neither. group_name is the exact string the provider sends.
CREATE TABLE oidc_group_mappings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    group_name text NOT NULL CHECK (octet_length(group_name) BETWEEN 1 AND 255),
    team_id uuid REFERENCES teams (id) ON DELETE CASCADE,
    role text CHECK (role IN ('owner', 'admin', 'member')),
    CHECK ((team_id IS NULL) = (role IS NULL))
);
CREATE UNIQUE INDEX oidc_group_mappings_team ON oidc_group_mappings (group_name, team_id) WHERE team_id IS NOT NULL;
CREATE UNIQUE INDEX oidc_group_mappings_admin ON oidc_group_mappings (group_name) WHERE team_id IS NULL;

-- A tombstone: a person took a group-given right away by hand, so the sync does not give it again
-- while the group still gives it. A NULL team_id is the instance admin right.
CREATE TABLE oidc_group_exclusions (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    team_id uuid REFERENCES teams (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX oidc_group_exclusions_team ON oidc_group_exclusions (user_id, team_id) WHERE team_id IS NOT NULL;
CREATE UNIQUE INDEX oidc_group_exclusions_admin ON oidc_group_exclusions (user_id) WHERE team_id IS NULL;

-- +goose Down
DROP TABLE oidc_group_exclusions;
DROP TABLE oidc_group_mappings;
ALTER TABLE team_members DROP COLUMN oidc_kept, DROP COLUMN oidc_granted;
