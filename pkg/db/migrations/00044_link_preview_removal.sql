-- +goose Up
-- A card can drop the previews of some of its addresses: a dismissed address is not in the card's
-- link_urls, so it is neither fetched nor shown. The rows go with the card.
CREATE TABLE card_preview_dismissals (
    card_id uuid NOT NULL REFERENCES cards (id) ON DELETE CASCADE,
    url     text NOT NULL,
    PRIMARY KEY (card_id, url)
);

-- A board can turn previews off for all its cards (its cached previews are deleted then), and a
-- user can choose not to see any.
ALTER TABLE boards ADD COLUMN link_previews_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE users ADD COLUMN show_link_previews boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE users DROP COLUMN show_link_previews;
ALTER TABLE boards DROP COLUMN link_previews_enabled;
DROP TABLE card_preview_dismissals;
