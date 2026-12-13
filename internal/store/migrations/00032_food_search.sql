-- +goose Up
-- +goose StatementBegin
-- «Покушать»: индексы поиска рецептов (F3-1). Каталог около 120 тыс. записей:
-- фильтры кухни, типа блюда, времени и ярлыков должны отвечать из индексов, а
-- не перебором, а выборка «только сопоставленные» для семьи с аллергией —
-- своим частичным индексом под порядок по рейтингу.
CREATE INDEX IF NOT EXISTS food_recipes_labels_idx ON food_recipes USING gin (labels);
CREATE INDEX IF NOT EXISTS food_recipes_cuisine_idx ON food_recipes (cuisine);
CREATE INDEX IF NOT EXISTS food_recipes_dish_type_idx ON food_recipes (dish_type);
CREATE INDEX IF NOT EXISTS food_recipes_total_min_idx ON food_recipes (total_min);
CREATE INDEX IF NOT EXISTS food_recipes_matched_rating_idx ON food_recipes (rating_bayes DESC, id)
    WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL AND all_matched;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS food_recipes_matched_rating_idx;
DROP INDEX IF EXISTS food_recipes_total_min_idx;
DROP INDEX IF EXISTS food_recipes_dish_type_idx;
DROP INDEX IF EXISTS food_recipes_cuisine_idx;
DROP INDEX IF EXISTS food_recipes_labels_idx;
-- +goose StatementEnd
