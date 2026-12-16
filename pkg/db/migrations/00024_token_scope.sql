-- +goose Up
-- Read tokens may only make GET and HEAD requests.
ALTER TABLE api_tokens ADD COLUMN scope text NOT NULL DEFAULT 'write' CHECK (scope IN ('read', 'write'));

-- +goose Down
ALTER TABLE api_tokens DROP COLUMN scope;
