-- +goose Up
-- +goose StatementBegin
-- Why a URL import failed (docs/food/DESIGN.md, recipe by link): the user
-- text in `error` stays short and Russian, the technical cause, the size of
-- the fetched page, whether it carried schema.org markup and the agent's own
-- diagnosis of the failure are kept next to it so a failed import can be
-- analysed later. The analysis is written by a background call to the agent.
ALTER TABLE food_recipe_imports
    ADD COLUMN fail_detail  text        NOT NULL DEFAULT '',
    ADD COLUMN page_bytes   integer     NOT NULL DEFAULT 0,
    ADD COLUMN had_markup   boolean     NOT NULL DEFAULT false,
    ADD COLUMN analysis     text        NOT NULL DEFAULT '',
    ADD COLUMN analyzed_at  timestamptz;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_recipe_imports
    DROP COLUMN analyzed_at,
    DROP COLUMN analysis,
    DROP COLUMN had_markup,
    DROP COLUMN page_bytes,
    DROP COLUMN fail_detail;
-- +goose StatementEnd
