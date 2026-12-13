-- +goose Up
-- +goose StatementBegin
-- «Покушать»: при равном рейтинге выше рецепт с большим числом просмотров
-- (DESIGN §3, решение владельца 13.12.2026). Частичные индексы порядка
-- каталога повторяют новый порядок (rating_bayes, views, id).
DROP INDEX IF EXISTS food_recipes_rating_idx;
CREATE INDEX food_recipes_rating_idx ON food_recipes (rating_bayes DESC, views DESC NULLS LAST, id)
    WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL;
DROP INDEX IF EXISTS food_recipes_matched_rating_idx;
CREATE INDEX food_recipes_matched_rating_idx ON food_recipes (rating_bayes DESC, views DESC NULLS LAST, id)
    WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL AND all_matched;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS food_recipes_matched_rating_idx;
CREATE INDEX food_recipes_matched_rating_idx ON food_recipes (rating_bayes DESC, id)
    WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL AND all_matched;
DROP INDEX IF EXISTS food_recipes_rating_idx;
CREATE INDEX food_recipes_rating_idx ON food_recipes (rating_bayes DESC, id)
    WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL;
-- +goose StatementEnd
