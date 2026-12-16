-- +goose Up
-- Emoji reactions to cards, comments and chat messages (docs/design.md, "Reactions"). One row
-- is one person's one emoji on one item; exactly one of the three item columns is set, and the
-- foreign keys delete the reactions with the item (and with the person). emoji is the fully
-- qualified spelling of one emoji of the bundled list, checked by the API; the length check only
-- bounds what a bug could store (the longest emoji has 8 code points).
CREATE TABLE reactions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    card_id         uuid REFERENCES cards ON DELETE CASCADE,
    comment_id      uuid REFERENCES comments ON DELETE CASCADE,
    chat_message_id uuid REFERENCES chat_messages ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    emoji           text NOT NULL CHECK (char_length(emoji) BETWEEN 1 AND 16),
    created_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(card_id, comment_id, chat_message_id) = 1)
);

-- One reaction per person and emoji on an item; these also find the reactions of an item.
CREATE UNIQUE INDEX reactions_card_idx ON reactions (card_id, user_id, emoji) WHERE card_id IS NOT NULL;
CREATE UNIQUE INDEX reactions_comment_idx ON reactions (comment_id, user_id, emoji) WHERE comment_id IS NOT NULL;
CREATE UNIQUE INDEX reactions_chat_message_idx ON reactions (chat_message_id, user_id, emoji) WHERE chat_message_id IS NOT NULL;
-- Deleting a user deletes their reactions.
CREATE INDEX reactions_user_idx ON reactions (user_id);

-- +goose Down
DROP TABLE reactions;
