-- +goose Up
-- +goose StatementBegin
-- Sections of the WebApp the user hid from their menu. Hidden ones are stored,
-- not visible ones, so a new section appears for everybody.
ALTER TABLE users ADD COLUMN disabled_modules text[] NOT NULL DEFAULT '{}';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE users DROP COLUMN disabled_modules;
-- +goose StatementEnd
