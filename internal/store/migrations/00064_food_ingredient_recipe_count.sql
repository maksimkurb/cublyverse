-- +goose Up
-- +goose StatementBegin
-- How many visible main catalogue recipes use the ingredient: the ingredient
-- search orders its suggestions by it. The import and the source switch keep
-- it current (FoodRecomputeIngredientRecipeCounts).
ALTER TABLE food_ingredients ADD COLUMN recipe_count integer NOT NULL DEFAULT 0;

UPDATE food_ingredients i SET recipe_count = c.n
FROM (
    SELECT ri.ingredient_id, count(DISTINCT ri.recipe_id)::integer AS n
    FROM food_recipe_ingredients ri
    JOIN food_recipes r ON r.id = ri.recipe_id
    WHERE r.workspace_id IS NULL AND r.canonical_id IS NULL AND r.hidden_at IS NULL
      AND ri.ingredient_id IS NOT NULL
    GROUP BY ri.ingredient_id
) c
WHERE i.id = c.ingredient_id;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_ingredients DROP COLUMN recipe_count;
-- +goose StatementEnd
