-- +goose Up
-- Field-length limits (docs/design.md, "Content limits"): titles and names 512 characters, emails 254, texts 65,536
-- characters. The API enforces them with a 400; the CHECKs are the backstop. Longer values stored
-- before this are cut first.
-- Emails are not cut: that would change an account's address and could collide on the unique index.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM users WHERE char_length(email) > 254) THEN
        RAISE EXCEPTION 'cannot add the email length limit: a user has an email address longer than 254 characters, shorten or remove it first';
    END IF;
    UPDATE external_identities SET email = '' WHERE char_length(email) > 254;
END $$;
-- +goose StatementEnd
UPDATE teams SET name = left(name, 512) WHERE char_length(name) > 512;
UPDATE teams SET description = left(description, 65536) WHERE char_length(description) > 65536;
UPDATE boards SET title = left(title, 512) WHERE char_length(title) > 512;
UPDATE lists SET title = left(title, 512) WHERE char_length(title) > 512;
UPDATE cards SET title = left(title, 512) WHERE char_length(title) > 512;
UPDATE cards SET description = left(description, 65536) WHERE char_length(description) > 65536;
UPDATE labels SET name = left(name, 512) WHERE char_length(name) > 512;
UPDATE checklists SET title = left(title, 512) WHERE char_length(title) > 512;
UPDATE checklist_items SET text = left(text, 512) WHERE char_length(text) > 512;
UPDATE comments SET body = left(body, 65536) WHERE char_length(body) > 65536;
UPDATE chat_messages SET body = left(body, 65536) WHERE char_length(body) > 65536;

ALTER TABLE users ADD CONSTRAINT users_email_length CHECK (char_length(email) <= 254);
ALTER TABLE external_identities ADD CONSTRAINT external_identities_email_length CHECK (char_length(email) <= 254);
ALTER TABLE teams ADD CONSTRAINT teams_name_length CHECK (char_length(name) <= 512);
ALTER TABLE teams ADD CONSTRAINT teams_description_length CHECK (char_length(description) <= 65536);
ALTER TABLE boards ADD CONSTRAINT boards_title_length CHECK (char_length(title) <= 512);
ALTER TABLE lists ADD CONSTRAINT lists_title_length CHECK (char_length(title) <= 512);
ALTER TABLE cards ADD CONSTRAINT cards_title_length CHECK (char_length(title) <= 512);
ALTER TABLE cards ADD CONSTRAINT cards_description_length CHECK (char_length(description) <= 65536);
ALTER TABLE labels ADD CONSTRAINT labels_name_length CHECK (char_length(name) <= 512);
ALTER TABLE checklists ADD CONSTRAINT checklists_title_length CHECK (char_length(title) <= 512);
ALTER TABLE checklist_items ADD CONSTRAINT checklist_items_text_length CHECK (char_length(text) <= 512);
ALTER TABLE comments ADD CONSTRAINT comments_body_length CHECK (char_length(body) <= 65536);
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_body_length CHECK (char_length(body) <= 65536);

-- +goose Down
-- Lossy: only the limits go; the texts the Up cut and the external emails it cleared stay as they are.
ALTER TABLE users DROP CONSTRAINT users_email_length;
ALTER TABLE external_identities DROP CONSTRAINT external_identities_email_length;
ALTER TABLE teams DROP CONSTRAINT teams_name_length;
ALTER TABLE teams DROP CONSTRAINT teams_description_length;
ALTER TABLE boards DROP CONSTRAINT boards_title_length;
ALTER TABLE lists DROP CONSTRAINT lists_title_length;
ALTER TABLE cards DROP CONSTRAINT cards_title_length;
ALTER TABLE cards DROP CONSTRAINT cards_description_length;
ALTER TABLE labels DROP CONSTRAINT labels_name_length;
ALTER TABLE checklists DROP CONSTRAINT checklists_title_length;
ALTER TABLE checklist_items DROP CONSTRAINT checklist_items_text_length;
ALTER TABLE comments DROP CONSTRAINT comments_body_length;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_body_length;
