-- +goose Up
-- +goose StatementBegin
-- Live shopping messages (docs/food/DESIGN.md §5): one row per message the
-- bot sent for a week's «Купить» list, so a later list change can edit every
-- copy in place (Telegram and Matrix alike) for 24 hours. The text is never
-- stored: it is rebuilt from the shopping list on every sync.
CREATE TABLE food_shopping_live_messages (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id      uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id           uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    week              date        NOT NULL,
    platform          text        NOT NULL,
    conversation_id   text        NOT NULL,
    remote_message_id text        NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_shopping_live_messages_week_monday CHECK (extract(isodow FROM week) = 1),
    CONSTRAINT food_shopping_live_messages_message_unique UNIQUE (platform, conversation_id, remote_message_id)
);

-- The sync reads the tracked messages of a space oldest first and drops the
-- ones older than a day.
CREATE INDEX food_shopping_live_messages_workspace_created_idx
    ON food_shopping_live_messages (workspace_id, created_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_shopping_live_messages;
-- +goose StatementEnd
