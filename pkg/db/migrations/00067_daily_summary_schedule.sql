-- +goose Up
-- The schedule of the summary email (see "Daily summary mail" in docs/design.md). Its state is on the
-- user, like the columns of the mail copies: the switch, when the summary goes out and when the last
-- one was claimed.
ALTER TABLE users
    ADD COLUMN daily_summary boolean NOT NULL DEFAULT false,
    -- The local hour, whole hours only.
    ADD COLUMN daily_summary_hour smallint NOT NULL DEFAULT 7 CHECK (daily_summary_hour BETWEEN 0 AND 23),
    ADD COLUMN daily_summary_frequency text NOT NULL DEFAULT 'daily' CHECK (daily_summary_frequency IN ('daily', 'weekdays', 'weekly')),
    -- The ISO weekday of the weekly summary (7 is Sunday); ignored by the other frequencies.
    ADD COLUMN daily_summary_weekday smallint NOT NULL DEFAULT 7 CHECK (daily_summary_weekday BETWEEN 1 AND 7),
    -- An IANA name, null until the switch is first turned on. The API checks it, see daily_summary_zone_ok.
    ADD COLUMN daily_summary_time_zone text,
    -- When the last summary was claimed, and the local date of that claim (the guard of one a day).
    ADD COLUMN daily_summary_last_at timestamptz,
    ADD COLUMN daily_summary_last_date date,
    -- No summary is tried before this: the wait after a failed mail.
    ADD COLUMN daily_summary_retry_at timestamptz;
-- What the summary job scans: only the users who have it on.
CREATE INDEX users_daily_summary_idx ON users (id) WHERE daily_summary;

-- What "changed" asks of the activity of a card: the newest rows after a time, which a card with
-- a long history must not make the summary read through (activity_card_idx finds the card's rows
-- but cannot skip the old ones).
CREATE INDEX activity_card_created_idx ON activity (card_id, created_at DESC) WHERE card_id IS NOT NULL;

-- Whether the database can compute with a time zone name. The summary job calls it before it
-- evaluates AT TIME ZONE, which raises an error for a name the installed tzdata does not know and
-- would fail the claim of every user. STABLE and not IMMUTABLE: the answer depends on the tzdata.
-- It stays PARALLEL UNSAFE (the default): the EXCEPTION block opens a subtransaction.
-- +goose StatementBegin
CREATE FUNCTION daily_summary_zone_ok(zone text) RETURNS boolean
LANGUAGE plpgsql STABLE AS $$
BEGIN
    PERFORM now() AT TIME ZONE zone;
    RETURN true;
EXCEPTION WHEN OTHERS THEN
    RETURN false;
END
$$;
-- +goose StatementEnd

-- Summaries are logged on their own channel, so that they do not use up the cap of digests a day.
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_channel_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_channel_check CHECK (channel IN ('push', 'mail', 'summary'));

-- +goose Down
DELETE FROM notification_deliveries WHERE channel = 'summary';
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_channel_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_channel_check CHECK (channel IN ('push', 'mail'));
DROP FUNCTION daily_summary_zone_ok(text);
DROP INDEX activity_card_created_idx;
DROP INDEX users_daily_summary_idx;
ALTER TABLE users
    DROP COLUMN daily_summary,
    DROP COLUMN daily_summary_hour,
    DROP COLUMN daily_summary_frequency,
    DROP COLUMN daily_summary_weekday,
    DROP COLUMN daily_summary_time_zone,
    DROP COLUMN daily_summary_last_at,
    DROP COLUMN daily_summary_last_date,
    DROP COLUMN daily_summary_retry_at;
