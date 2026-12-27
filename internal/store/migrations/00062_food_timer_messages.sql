-- +goose Up
-- +goose StatementBegin
-- The chat messages about a timer: stopping it anywhere rewrites them, so no
-- button of a stopped timer stays behind.
ALTER TABLE food_timers
    ADD COLUMN messages jsonb NOT NULL DEFAULT '[]';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_timers DROP COLUMN messages;
-- +goose StatementEnd
