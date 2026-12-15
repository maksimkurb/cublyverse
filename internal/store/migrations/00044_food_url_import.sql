-- +goose Up
-- +goose StatementBegin
-- Cook by link: a URL import job of a food space. Starting an import creates
-- the private recipe at once (source manual, source_url kept, title from the
-- host until the parse lands), so the job row carries the user-visible state:
-- progress step, failure with the step it stopped at, and the recipe the
-- review screen edits. Jobs survive restarts: pending/stale rows are picked
-- up again by the runner.
CREATE TABLE food_recipe_imports (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid       NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    url         text        NOT NULL,
    state       text        NOT NULL DEFAULT 'pending',
    step        text        NOT NULL DEFAULT 'fetch',
    error       text        NOT NULL DEFAULT '',
    recipe_id   uuid        REFERENCES food_recipes (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_recipe_imports_state_check
        CHECK (state IN ('pending', 'running', 'awaiting_review', 'failed', 'done')),
    CONSTRAINT food_recipe_imports_step_check
        CHECK (step IN ('fetch', 'parse', 'photos', 'match', 'review'))
);
CREATE INDEX food_recipe_imports_pending_idx
    ON food_recipe_imports (updated_at) WHERE state IN ('pending', 'running');
CREATE INDEX food_recipe_imports_ws_idx
    ON food_recipe_imports (workspace_id, created_at DESC);

-- Photos downloaded for own (imported) recipes: stored bytes, downscaled to
-- at most 1280 px and re-encoded as JPEG (at most 300 KB) by the importer, so
-- a recipe keeps its pictures even when the source site drops them. kind is
-- 'main' (the recipe photo) or 'step' (step_pos holds the step position).
CREATE TABLE food_recipe_photos (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid       NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    recipe_id   uuid        NOT NULL REFERENCES food_recipes (id) ON DELETE CASCADE,
    kind        text        NOT NULL,
    step_pos    integer     NOT NULL DEFAULT -1,
    data        bytea       NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_recipe_photos_kind_check CHECK (kind IN ('main', 'step')),
    CONSTRAINT food_recipe_photos_step_check
        CHECK ((kind = 'step' AND step_pos >= 0) OR (kind = 'main' AND step_pos = -1))
);
CREATE UNIQUE INDEX food_recipe_photos_unique_idx
    ON food_recipe_photos (recipe_id, kind, step_pos);
CREATE INDEX food_recipe_photos_ws_idx ON food_recipe_photos (workspace_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_recipe_photos;
DROP TABLE food_recipe_imports;
-- +goose StatementEnd
