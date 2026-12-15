-- +goose Up
-- Invite links for the registration mode "invite". Only the hash of the token is stored, like
-- sessions; the link is shown once, when it is created.
CREATE TABLE invites (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash bytea NOT NULL UNIQUE,
    team_id    uuid REFERENCES teams ON DELETE CASCADE,
    created_by uuid REFERENCES users ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    max_uses   integer NOT NULL CHECK (max_uses > 0),
    uses       integer NOT NULL DEFAULT 0,
    revoked_at timestamptz
);
CREATE INDEX invites_team_id_idx ON invites (team_id);

-- +goose Down
DROP TABLE invites;
