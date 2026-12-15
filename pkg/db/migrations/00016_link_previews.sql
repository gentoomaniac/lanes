-- +goose Up
-- link_urls are the addresses a card shows previews for (its title when that is one address, then
-- those in the description, at most three, normalised). NULL means not worked out yet: the
-- preview sweep fills it for rows that existed before this migration and for imports.
ALTER TABLE cards ADD COLUMN link_urls text[];
CREATE INDEX cards_link_urls_idx ON cards USING gin (link_urls);

-- The cache of fetched pages, one entry per board and normalised address, so that what one board
-- fetched is never shown on another. A row with an error and without a title or picture is a
-- failed fetch; it is kept until expires_at so that the page is not fetched again at once.
-- image_key and favicon_key are keys of the file store, size_bytes their total size and
-- last_used_at is for evicting the least recently used when the cache is over its size setting.
-- There is no foreign key to boards: the sweep deletes entries nothing links to, with their files.
CREATE TABLE link_previews (
    board_id     uuid NOT NULL,
    url          text NOT NULL,
    fetched_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL DEFAULT now(),
    error        text,
    title        text NOT NULL DEFAULT '',
    description  text NOT NULL DEFAULT '',
    site_name    text NOT NULL DEFAULT '',
    image_key    text,
    favicon_key  text,
    size_bytes   bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (board_id, url)
);
CREATE INDEX link_previews_expires_idx ON link_previews (expires_at);
CREATE INDEX link_previews_used_idx ON link_previews (last_used_at) WHERE size_bytes > 0;

-- +goose Down
DROP TABLE link_previews;
DROP INDEX cards_link_urls_idx;
ALTER TABLE cards DROP COLUMN link_urls;
