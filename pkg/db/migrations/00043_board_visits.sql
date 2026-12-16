-- +goose Up
-- The boards a person opened last, for the "Recently viewed" section of the home page. Kept on
-- the server so that it follows the person across devices; the API keeps a few per person.
CREATE TABLE board_visits (
    user_id    uuid        NOT NULL REFERENCES users ON DELETE CASCADE,
    board_id   uuid        NOT NULL REFERENCES boards ON DELETE CASCADE,
    visited_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, board_id)
);
CREATE INDEX board_visits_board_id_idx ON board_visits (board_id);

-- +goose Down
DROP TABLE board_visits;
