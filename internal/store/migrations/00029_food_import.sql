-- +goose Up
-- +goose StatementBegin
-- «Покушать»: what the povarenok import (F2-1) needs the catalogue table to
-- say. Unknown is now different from zero: a recipe without a likes count or
-- without servings stores NULL, and readers substitute their own default
-- (docs/food/DESIGN.md §2, §3). The source rubrics are kept so the later
-- pipeline stages (dish type, cuisine, equipment) can run from the database
-- without reading the dataset again.
ALTER TABLE food_recipes ADD COLUMN source_rubrics text[] NOT NULL DEFAULT '{}';
ALTER TABLE food_recipes ALTER COLUMN likes DROP NOT NULL;
ALTER TABLE food_recipes ALTER COLUMN likes DROP DEFAULT;
ALTER TABLE food_recipes ALTER COLUMN servings DROP NOT NULL;
ALTER TABLE food_recipes ALTER COLUMN servings DROP DEFAULT;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
UPDATE food_recipes SET likes = 0 WHERE likes IS NULL;
UPDATE food_recipes SET servings = 1 WHERE servings IS NULL;
ALTER TABLE food_recipes ALTER COLUMN servings SET DEFAULT 1;
ALTER TABLE food_recipes ALTER COLUMN servings SET NOT NULL;
ALTER TABLE food_recipes ALTER COLUMN likes SET DEFAULT 0;
ALTER TABLE food_recipes ALTER COLUMN likes SET NOT NULL;
ALTER TABLE food_recipes DROP COLUMN source_rubrics;
-- +goose StatementEnd
