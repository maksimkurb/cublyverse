-- Step markup of F2-7: the LLM annotation of the steps of one recipe
-- (DESIGN §3, "Разметка шагов"). The columns live on food_recipe_steps since
-- migration 00025; these queries only read and write them. The markup is
-- computed and fully validated in memory first and written in one
-- transaction, never fixed up afterwards.

-- name: FoodMarkupRecipe :one
-- The hash and the markup state of one recipe. A missing recipe is no rows.
SELECT content_hash, steps_annotated_at
FROM food_recipes
WHERE id = $1;

-- name: FoodMarkupDayCount :one
-- How many recipes were marked up since the given instant (the start of the
-- day in UTC): the FOOD_ENRICH_DAILY_LIMIT counter.
SELECT count(*)::bigint AS marked
FROM food_recipes
WHERE steps_annotated_at >= $1;

-- name: FoodSaveStepMarkup :exec
-- Writes the validated markup of one step: the annotated text with the badge
-- spans and the timers. refs and timers arrive as encoded JSON.
UPDATE food_recipe_steps
SET text_annotated = $3, refs = $4, timers = $5
WHERE recipe_id = $1 AND pos = $2;

-- name: FoodMarkRecipeAnnotated :exec
-- Marks the recipe annotated after every step row carries validated markup.
UPDATE food_recipes
SET steps_annotated_at = now()
WHERE id = $1;

-- name: FoodClearStepMarkup :exec
-- Drops the step markup of a recipe whose content changed (an own-recipe
-- edit): the rows keep their text, only the annotation goes.
UPDATE food_recipe_steps
SET text_annotated = NULL, refs = '[]', timers = '[]'
WHERE recipe_id = $1;
