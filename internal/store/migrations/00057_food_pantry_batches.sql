-- +goose Up
-- +goose StatementBegin
-- «Покушать»: one assistant update of «Дома» (food_pantry_update), kept with
-- the rows before and after so it can be undone.
CREATE TABLE food_pantry_batches (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid        REFERENCES users (id) ON DELETE SET NULL,
    changes      jsonb       NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    undone_at    timestamptz
);
CREATE INDEX food_pantry_batches_workspace_idx ON food_pantry_batches (workspace_id, created_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_pantry_batches;
-- +goose StatementEnd
