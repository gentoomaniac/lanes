-- +goose Up
CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text NOT NULL,
    name          text NOT NULL,
    password_hash text NOT NULL,
    avatar_color  text NOT NULL DEFAULT '#0079bf',
    theme         text NOT NULL DEFAULT 'system' CHECK (theme IN ('system', 'light', 'dark')),
    is_admin      boolean NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now()
);
-- The API stores emails lowercased; the index makes uniqueness case-insensitive regardless.
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

CREATE TABLE teams (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE team_members (
    team_id uuid NOT NULL REFERENCES teams ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    role    text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    PRIMARY KEY (team_id, user_id)
);
CREATE INDEX team_members_user_id_idx ON team_members (user_id);

CREATE TABLE boards (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title      text NOT NULL,
    team_id    uuid REFERENCES teams ON DELETE CASCADE,
    owner_id   uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    visibility text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team', 'public')),
    background text NOT NULL DEFAULT 'color:#0079bf',
    archived   boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX boards_team_id_idx ON boards (team_id);
CREATE INDEX boards_owner_id_idx ON boards (owner_id);

CREATE TABLE board_members (
    board_id uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    role     text NOT NULL CHECK (role IN ('admin', 'member', 'observer')),
    PRIMARY KEY (board_id, user_id)
);
CREATE INDEX board_members_user_id_idx ON board_members (user_id);

CREATE TABLE board_stars (
    board_id uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (board_id, user_id)
);

CREATE TABLE lists (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    title    text NOT NULL,
    position double precision NOT NULL,
    archived boolean NOT NULL DEFAULT false
);
CREATE INDEX lists_board_id_idx ON lists (board_id);

CREATE TABLE cards (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    list_id      uuid NOT NULL REFERENCES lists ON DELETE CASCADE,
    board_id     uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    title        text NOT NULL,
    description  text NOT NULL DEFAULT '',
    position     double precision NOT NULL,
    due_at       timestamptz,
    due_complete boolean NOT NULL DEFAULT false,
    start_at     timestamptz,
    cover_color  text,
    archived     boolean NOT NULL DEFAULT false,
    created_by   uuid REFERENCES users ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX cards_list_id_idx ON cards (list_id);
CREATE INDEX cards_board_id_idx ON cards (board_id);

CREATE TABLE labels (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    name     text NOT NULL DEFAULT '',
    color    text NOT NULL
);
CREATE INDEX labels_board_id_idx ON labels (board_id);

CREATE TABLE card_labels (
    card_id  uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    label_id uuid NOT NULL REFERENCES labels ON DELETE CASCADE,
    PRIMARY KEY (card_id, label_id)
);

CREATE TABLE card_members (
    card_id uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (card_id, user_id)
);

CREATE TABLE checklists (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    card_id  uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    title    text NOT NULL,
    position double precision NOT NULL
);
CREATE INDEX checklists_card_id_idx ON checklists (card_id);

CREATE TABLE checklist_items (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    checklist_id uuid NOT NULL REFERENCES checklists ON DELETE CASCADE,
    text         text NOT NULL,
    done         boolean NOT NULL DEFAULT false,
    position     double precision NOT NULL
);
CREATE INDEX checklist_items_checklist_id_idx ON checklist_items (checklist_id);

CREATE TABLE comments (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    card_id    uuid NOT NULL REFERENCES cards ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    body       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at  timestamptz
);
CREATE INDEX comments_card_id_idx ON comments (card_id);

CREATE TABLE activity (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    board_id   uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    card_id    uuid REFERENCES cards ON DELETE SET NULL,
    user_id    uuid REFERENCES users ON DELETE SET NULL,
    kind       text NOT NULL,
    data       jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX activity_board_id_idx ON activity (board_id, id DESC);

-- +goose Down
DROP TABLE activity, comments, checklist_items, checklists, card_members, card_labels, labels,
    cards, lists, board_stars, board_members, boards, team_members, teams, sessions, users;
