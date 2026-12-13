-- +goose Up
-- +goose StatementBegin
-- «Покушать»: presence of the live-update stream (docs/food/DESIGN.md §6,
-- story F7-1). One row per member with the last heartbeat of an open stream;
-- "in the module" means last_seen within the presence TTL. Personal rows go
-- with the user, everything goes with the space.
CREATE TABLE food_presence (
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    last_seen    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_presence;
-- +goose StatementEnd
