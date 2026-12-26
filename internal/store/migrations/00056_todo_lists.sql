-- +goose Up
-- +goose StatementBegin
-- «Напоминания»: to-do lists. A list belongs to its owner, who picks the people
-- who see and change it; access is per list, not per space.
CREATE TABLE todo_lists (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title      text        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 80),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX todo_lists_owner_idx ON todo_lists (owner_id);

-- Everybody who has access, the owner included.
CREATE TABLE todo_list_members (
    list_id    uuid        NOT NULL REFERENCES todo_lists (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (list_id, user_id)
);
CREATE INDEX todo_list_members_user_idx ON todo_list_members (user_id);

CREATE TABLE todo_items (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    list_id    uuid        NOT NULL REFERENCES todo_lists (id) ON DELETE CASCADE,
    text       text        NOT NULL CHECK (char_length(text) BETWEEN 1 AND 500),
    created_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    done_at    timestamptz,
    done_by    uuid        REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX todo_items_list_idx ON todo_items (list_id, created_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE todo_items;
DROP TABLE todo_list_members;
DROP TABLE todo_lists;
-- +goose StatementEnd
