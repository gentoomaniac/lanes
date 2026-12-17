-- +goose Up
-- The browsers that get Web Push notifications (see "Web Push and mail copies" in docs/design.md).
-- The endpoint is where the push service of the browser is told to wake it; the keys encrypt what
-- is sent. Every route that makes a row checks the endpoint against the allowlist of push services.
CREATE TABLE push_subscriptions (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid        NOT NULL REFERENCES users ON DELETE CASCADE,
    endpoint        text        NOT NULL UNIQUE CHECK (char_length(endpoint) <= 1024),
    p256dh          bytea       NOT NULL CHECK (octet_length(p256dh) = 65),
    auth            bytea       NOT NULL CHECK (octet_length(auth) = 16),
    label           text        NOT NULL CHECK (char_length(label) <= 80),
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_success_at timestamptz,
    -- failures in a row; the sender deletes a subscription at 10
    failures        int         NOT NULL DEFAULT 0,
    -- raised whenever the owner, the endpoint or the keys change; the sender names it with the id
    -- when it counts or deletes after an answer, so that an answer about an earlier state of the
    -- row (another account's browser, an older endpoint) changes nothing
    generation      bigint      NOT NULL DEFAULT 1
);
CREATE INDEX push_subscriptions_user_id_idx ON push_subscriptions (user_id);

-- A device that was removed from another device. Without it the removed browser would bring its
-- subscription back at its next page load; its PUT of a tombstoned endpoint is answered 410 instead.
-- Only a hash of the endpoint is kept. The cleanup job deletes rows after 90 days.
CREATE TABLE push_endpoint_tombstones (
    user_id       uuid        NOT NULL REFERENCES users ON DELETE CASCADE,
    endpoint_hash bytea       NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, endpoint_hash)
);
CREATE INDEX push_endpoint_tombstones_created_at_idx ON push_endpoint_tombstones (created_at);

-- The id a repair PUT returned for a device that a later renewal merged into the original row: a
-- removal by the old id still finds the device. Rows go with the device and after 90 days.
CREATE TABLE push_subscription_aliases (
    alias_id        uuid        PRIMARY KEY,
    subscription_id uuid        NOT NULL REFERENCES push_subscriptions ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX push_subscription_aliases_subscription_id_idx ON push_subscription_aliases (subscription_id);
CREATE INDEX push_subscription_aliases_created_at_idx ON push_subscription_aliases (created_at);

-- +goose Down
DROP TABLE push_subscription_aliases;
DROP TABLE push_endpoint_tombstones;
DROP TABLE push_subscriptions;
