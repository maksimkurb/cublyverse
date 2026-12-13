-- +goose Up
-- +goose StatementBegin
-- «Покушать»: предложения агента (docs/food/DESIGN.md §7, story F9-2).
-- One row per proposal; the shared part (ops) applies to the space, the
-- personal part (memories + feedback.set ops) belongs to the author.
-- Personal rows go with the user, everything goes with the space.
CREATE TABLE food_proposals (
    id              uuid        NOT NULL PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id    uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source          text        NOT NULL CHECK (source IN ('voice', 'mcp')),
    screen          text        NULL,
    transcript      text        NULL,
    explanation     text        NOT NULL DEFAULT '',
    ops             jsonb       NOT NULL DEFAULT '[]'::jsonb,
    memories        jsonb       NOT NULL DEFAULT '[]'::jsonb,
    status          text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'rejected', 'expired')),
    personal_status text        NOT NULL DEFAULT 'pending' CHECK (personal_status IN ('none', 'pending', 'applied', 'dropped')),
    error           jsonb       NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    apply_until     timestamptz NOT NULL,
    purge_at        timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX food_proposals_space_status_idx ON food_proposals (workspace_id, status);
CREATE INDEX food_proposals_author_idx ON food_proposals (workspace_id, user_id, status);
CREATE INDEX food_proposals_apply_until_idx ON food_proposals (apply_until) WHERE status = 'pending';
CREATE INDEX food_proposals_purge_idx ON food_proposals (purge_at) WHERE transcript IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_proposals;
-- +goose StatementEnd
