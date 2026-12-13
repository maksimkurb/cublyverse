-- name: FoodExistingRecipes :many
-- The catalogue recipes of one source among the given source ids, with the
-- hash the importer compares against.
SELECT id, source_id, content_hash
FROM food_recipes
WHERE source = sqlc.arg(source)::text
  AND workspace_id IS NULL
  AND source_id = ANY(sqlc.arg(source_ids)::text[]);

-- name: FoodCopyRecipes :copyfrom
INSERT INTO food_recipes (
    id, source, source_id, source_url, source_lastmod, content_hash,
    views, likes, title, description, course, source_rubrics,
    servings, total_min, kcal, protein, fat, carbs
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18);

-- name: FoodUpdateImportedRecipe :exec
-- A changed source record: every imported field is replaced, the annotation of
-- the steps is dropped (the steps may have changed). Fields later stages own
-- (dish type, cuisine, allergens, rating, duplicates) are left alone.
UPDATE food_recipes SET
    source_url = sqlc.arg(source_url), source_lastmod = sqlc.arg(source_lastmod),
    content_hash = sqlc.arg(content_hash), imported_at = now(),
    views = sqlc.arg(views), likes = sqlc.arg(likes),
    title = sqlc.arg(title), description = sqlc.arg(description),
    course = sqlc.arg(course), source_rubrics = sqlc.arg(source_rubrics),
    servings = sqlc.arg(servings), total_min = sqlc.arg(total_min),
    kcal = sqlc.arg(kcal), protein = sqlc.arg(protein), fat = sqlc.arg(fat), carbs = sqlc.arg(carbs),
    steps_annotated_at = NULL
WHERE id = sqlc.arg(id);

-- name: FoodDeleteRecipeIngredients :exec
DELETE FROM food_recipe_ingredients WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodDeleteRecipeSteps :exec
DELETE FROM food_recipe_steps WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodCopyRecipeIngredients :copyfrom
INSERT INTO food_recipe_ingredients (recipe_id, pos, raw) VALUES ($1, $2, $3);

-- name: FoodCopyRecipeSteps :copyfrom
INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1, $2, $3);

-- name: FoodOpenImportRun :one
-- The newest unfinished run of a source: an interrupted import to continue.
SELECT source, started_at, cursor, stats, finished_at
FROM food_import_runs
WHERE source = $1 AND finished_at IS NULL
ORDER BY started_at DESC
LIMIT 1;

-- name: FoodStartImportRun :one
INSERT INTO food_import_runs (source, cursor, stats)
VALUES ($1, $2, $3)
RETURNING started_at;

-- name: FoodSaveImportRun :exec
UPDATE food_import_runs SET cursor = $3, stats = $4
WHERE source = $1 AND started_at = $2;

-- name: FoodFinishImportRun :exec
UPDATE food_import_runs SET cursor = $3, stats = $4, finished_at = now()
WHERE source = $1 AND started_at = $2;

-- name: FoodLatestImportRuns :many
-- The latest run of every source that has one.
SELECT DISTINCT ON (source) source, started_at, cursor, stats, finished_at
FROM food_import_runs
ORDER BY source, started_at DESC;

-- name: FoodRecipeCountsBySource :many
SELECT source, count(*)::bigint AS total, count(hidden_at)::bigint AS hidden
FROM food_recipes
WHERE workspace_id IS NULL
GROUP BY source
ORDER BY source;
