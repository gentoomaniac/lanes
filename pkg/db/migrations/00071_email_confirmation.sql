-- +goose Up
-- The address confirmation of the mail copies becomes the one confirmation of the account, shared
-- with two-step verification and the daily summary (see "Squatting" in docs/design.md). Names
-- only: nothing about what the column and table hold changes.
ALTER TABLE users RENAME COLUMN notification_mail_confirmed_email TO confirmed_email;
ALTER TABLE notification_mail_confirmations RENAME TO email_confirmations;
ALTER TABLE email_confirmations RENAME CONSTRAINT notification_mail_confirmations_pkey TO email_confirmations_pkey;
ALTER TABLE email_confirmations RENAME CONSTRAINT notification_mail_confirmations_token_hash_key TO email_confirmations_token_hash_key;
ALTER TABLE email_confirmations RENAME CONSTRAINT notification_mail_confirmations_user_id_fkey TO email_confirmations_user_id_fkey;

-- +goose Down
ALTER TABLE email_confirmations RENAME CONSTRAINT email_confirmations_user_id_fkey TO notification_mail_confirmations_user_id_fkey;
ALTER TABLE email_confirmations RENAME CONSTRAINT email_confirmations_token_hash_key TO notification_mail_confirmations_token_hash_key;
ALTER TABLE email_confirmations RENAME CONSTRAINT email_confirmations_pkey TO notification_mail_confirmations_pkey;
ALTER TABLE email_confirmations RENAME TO notification_mail_confirmations;
ALTER TABLE users RENAME COLUMN confirmed_email TO notification_mail_confirmed_email;
