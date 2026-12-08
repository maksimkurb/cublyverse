-- +goose Up
-- The user no longer has a profile time zone. Every reminder keeps its own
-- IANA zone, which the WebApp takes from the browser on each save; instants
-- (next_due_at, occurrences) were always stored as timestamptz, i.e. UTC.
ALTER TABLE users DROP COLUMN timezone;

-- +goose Down
ALTER TABLE users ADD COLUMN timezone text NOT NULL DEFAULT 'UTC';
