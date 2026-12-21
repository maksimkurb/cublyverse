-- +goose Up
-- +goose StatementBegin
-- The id of the Home Assistant timer that counts this one down on the speaker.
ALTER TABLE food_timers
    ADD COLUMN speaker_timer_id text NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_timers DROP COLUMN speaker_timer_id;
-- +goose StatementEnd
