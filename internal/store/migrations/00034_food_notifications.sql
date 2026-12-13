-- +goose Up
-- +goose StatementBegin
-- «Покушать»: отправленные уведомления (DESIGN §8, F12-1). Одна строка на
-- участника, вид и местную дату отправки, поэтому повторный прогон задачи за
-- ту же дату ничего не отправляет второй раз. Личные строки уходят вместе с
-- пользователем, общие — вместе с пространством.
CREATE TABLE food_notifications_sent (
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind         text        NOT NULL,
    for_date     date        NOT NULL,
    sent_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, kind, for_date),
    CONSTRAINT food_notifications_sent_kind_check CHECK (kind IN ('weekly', 'morning'))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_notifications_sent;
-- +goose StatementEnd
