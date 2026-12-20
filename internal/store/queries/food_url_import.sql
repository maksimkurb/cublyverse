-- name: CreateFoodRecipeImport :one
-- A URL import job plus its placeholder recipe is created in one statement
-- pair by the service (the recipe insert first, then this row).
INSERT INTO food_recipe_imports (workspace_id, user_id, url, recipe_id)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetFoodRecipeImport :one
SELECT * FROM food_recipe_imports
WHERE id = $1 AND workspace_id = $2;

-- name: ClaimFoodRecipeImport :one
-- Atomically takes a pending (or stale-running) job for this process.
UPDATE food_recipe_imports
SET state = 'running', updated_at = now()
WHERE id = $1
  AND (state = 'pending'
       OR (state = 'running' AND updated_at < sqlc.arg(stale_before)))
RETURNING *;

-- name: ListStaleFoodRecipeImports :many
SELECT id FROM food_recipe_imports
WHERE state = 'pending'
   OR (state = 'running' AND updated_at < $1)
ORDER BY created_at
LIMIT $2;

-- name: UpdateFoodRecipeImportProgress :exec
UPDATE food_recipe_imports
SET step = $2, state = 'running', updated_at = now()
WHERE id = $1;

-- name: FinishFoodRecipeImportAwaiting :exec
UPDATE food_recipe_imports
SET state = 'awaiting_review', step = 'review', error = '', updated_at = now()
WHERE id = $1;

-- name: FailFoodRecipeImport :exec
UPDATE food_recipe_imports
SET state = 'failed', error = $2, fail_detail = $3, page_bytes = $4,
    had_markup = $5, updated_at = now()
WHERE id = $1;

-- name: SetFoodRecipeImportAnalysis :exec
-- The agent's diagnosis of a failed import, written by a background call.
UPDATE food_recipe_imports
SET analysis = $2, analyzed_at = now()
WHERE id = $1;

-- name: DoneFoodRecipeImportByRecipe :exec
-- Saving the review form finishes the import: the recipe becomes a normal
-- own recipe and its import label goes away.
UPDATE food_recipe_imports
SET state = 'done', updated_at = now()
WHERE recipe_id = $1 AND state IN ('awaiting_review', 'failed');

-- name: FoodRecipeImportStatuses :many
-- The visible import state of recipes (the list/card label), newest job wins.
SELECT DISTINCT ON (recipe_id) recipe_id, state, step, error
FROM food_recipe_imports
WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[])
  AND state IN ('running', 'pending', 'awaiting_review', 'failed')
ORDER BY recipe_id, created_at DESC;

-- name: FoodRecipeImportStatus :one
SELECT state, step, error
FROM food_recipe_imports
WHERE recipe_id = $1
  AND state IN ('running', 'pending', 'awaiting_review', 'failed')
ORDER BY created_at DESC
LIMIT 1;

-- name: InsertFoodRecipePhoto :one
INSERT INTO food_recipe_photos (workspace_id, recipe_id, kind, step_pos, data, object_key)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (recipe_id, kind, step_pos) DO UPDATE SET data = EXCLUDED.data, object_key = EXCLUDED.object_key
RETURNING id;

-- name: GetFoodRecipePhoto :one
SELECT data, object_key FROM food_recipe_photos
WHERE id = $1 AND workspace_id = $2;

-- name: ListFoodRecipePhotosInDB :many
-- Photos whose bytes still live in the table (the startup mover uploads them).
SELECT id, workspace_id, recipe_id, kind, step_pos, data FROM food_recipe_photos
WHERE object_key IS NULL
ORDER BY created_at
LIMIT $1;

-- name: SetFoodRecipePhotoObject :exec
UPDATE food_recipe_photos SET object_key = $2, data = NULL WHERE id = $1 AND object_key IS NULL;

-- name: ListFoodRecipePhotoIDs :many
SELECT id, kind, step_pos FROM food_recipe_photos
WHERE recipe_id = $1
ORDER BY kind, step_pos;

-- name: SetFoodRecipeImportSourceURL :exec
-- The placeholder recipe of a fresh import already stores the URL; this
-- keeps the successful parse pointing at the final (post-redirect) address
-- handed back by the fetcher when it differs.
UPDATE food_recipes SET source_url = $2 WHERE id = $1;

-- name: SetFoodRecipeStoredImage :exec
-- Points the recipe photo at the stored-bytes row (sentinel
-- recipe-photo:<uuid>); the HTTP adapter turns it into the scoped photo
-- endpoint address.
UPDATE food_recipes SET image_url = $2 WHERE id = $1;

-- name: SetFoodRecipeNutritionIfMissing :exec
-- Applies the nutrition the page markup carried when the dictionary
-- computation found nothing (all ingredients unmatched).
UPDATE food_recipes SET
    kcal = COALESCE(kcal, $2), protein = COALESCE(protein, $3),
    fat = COALESCE(fat, $4), carbs = COALESCE(carbs, $5), fiber = COALESCE(fiber, $6)
WHERE id = $1;

-- name: SetFoodRecipeStepImage :exec
UPDATE food_recipe_steps SET image_url = $3 WHERE recipe_id = $1 AND pos = $2;
