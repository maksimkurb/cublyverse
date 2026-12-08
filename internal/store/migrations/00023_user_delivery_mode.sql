-- +goose Up
-- Where a user's reminders go when they bound several messengers. The default
-- keeps the old behaviour: Telegram, and Matrix only when Telegram fails.
ALTER TABLE users
    ADD COLUMN delivery_mode text NOT NULL DEFAULT 'telegram_then_matrix',
    ADD CONSTRAINT users_delivery_mode CHECK (delivery_mode IN ('telegram', 'matrix', 'telegram_then_matrix', 'all'));

-- +goose Down
ALTER TABLE users DROP COLUMN delivery_mode;
