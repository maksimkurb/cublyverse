-- +goose Up
-- +goose StatementBegin
-- Telegram shopping widgets (docs/food/DESIGN.md §5): one row per widget
-- message the bot sent, so a widget query can be traced back to the space,
-- week and recipient, and every active widget of a week can be updated when
-- the list changes. The widget HTML is immutable in Telegram; only chat_data
-- changes, and it is rebuilt from the shopping list, never stored here.
-- Rows go with the space or the user; a deleted message leaves a stale row
-- that the sync tolerates and cleans up.
CREATE TABLE food_shopping_widgets (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id      uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id           uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    week              date        NOT NULL,
    platform          text        NOT NULL,
    conversation_id   text        NOT NULL,
    remote_message_id text        NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_shopping_widgets_week_monday CHECK (extract(isodow FROM week) = 1),
    CONSTRAINT food_shopping_widgets_message_unique UNIQUE (platform, conversation_id, remote_message_id)
);

-- The sync reads every widget of a space (and rebuilds one week at a time).
CREATE INDEX food_shopping_widgets_workspace_week_idx ON food_shopping_widgets (workspace_id, week);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_shopping_widgets;
-- +goose StatementEnd
