-- +goose Up
-- What goes in the summary email (see "Daily summary mail" in docs/design.md): which boards and
-- cards, and which sections.
ALTER TABLE users
    -- True: all my boards. False: only the boards of daily_summary_boards.
    ADD COLUMN daily_summary_all_boards boolean NOT NULL DEFAULT true,
    -- True: only the cards assigned to me. False: all cards of the boards.
    ADD COLUMN daily_summary_assigned_only boolean NOT NULL DEFAULT true,
    ADD COLUMN daily_summary_overdue boolean NOT NULL DEFAULT true,
    ADD COLUMN daily_summary_due boolean NOT NULL DEFAULT true,
    ADD COLUMN daily_summary_soon boolean NOT NULL DEFAULT true,
    ADD COLUMN daily_summary_changed boolean NOT NULL DEFAULT true,
    ADD COLUMN daily_summary_notifications boolean NOT NULL DEFAULT true,
    -- The length of the "due soon" range in days.
    ADD COLUMN daily_summary_soon_days smallint NOT NULL DEFAULT 7 CHECK (daily_summary_soon_days BETWEEN 1 AND 14);

-- The boards a person picked. The rows count only while daily_summary_all_boards is false, and are
-- kept when it is switched back, so that the choice is not lost.
CREATE TABLE daily_summary_boards (
    user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    board_id uuid NOT NULL REFERENCES boards ON DELETE CASCADE,
    PRIMARY KEY (user_id, board_id)
);
CREATE INDEX daily_summary_boards_board_idx ON daily_summary_boards (board_id);

-- +goose Down
DROP TABLE daily_summary_boards;
ALTER TABLE users
    DROP COLUMN daily_summary_all_boards,
    DROP COLUMN daily_summary_assigned_only,
    DROP COLUMN daily_summary_overdue,
    DROP COLUMN daily_summary_due,
    DROP COLUMN daily_summary_soon,
    DROP COLUMN daily_summary_changed,
    DROP COLUMN daily_summary_notifications,
    DROP COLUMN daily_summary_soon_days;
