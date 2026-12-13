-- name: CreateFoodOwnRecipe :one
-- A hand-written recipe of a space (source manual). The ingredient, feature
-- and allergen pipeline stages fill in the computed columns after the insert;
-- the rating and duplicate columns stay at their defaults (a space recipe
-- never joins a duplicate group).
INSERT INTO food_recipes (workspace_id, source, source_id, title, description, servings, total_min, content_hash)
VALUES ($1, 'manual', $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetFoodRecipeForWrite :one
-- One recipe of any kind for the own-recipe writes. The service refuses a
-- recipe without a space (a catalogue one) with 403 and a foreign or missing
-- one with 404.
SELECT * FROM food_recipes
WHERE id = $1;

-- name: UpdateFoodOwnRecipe :exec
-- The new scalar fields of a space recipe. The step markup is always dropped:
-- a hand-written recipe has none, and an edit may have changed the text.
UPDATE food_recipes SET
    title = $2,
    description = $3,
    servings = $4,
    total_min = $5,
    content_hash = $6,
    steps_annotated_at = NULL
WHERE id = $1
  AND workspace_id = $7;

-- name: DeleteFoodOwnRecipe :execrows
-- Deletes a recipe of the space. Its plan entries keep the dish under its
-- title (recipe_id goes to NULL, title_snapshot stays).
DELETE FROM food_recipes
WHERE id = $1
  AND workspace_id = $2;

-- name: ListFoodOwnRecipeEquipment :many
-- The equipment codes of a space recipe, in order, before the features stage
-- rewrites them.
SELECT equipment_code
FROM food_recipe_equipment
WHERE recipe_id = $1
ORDER BY equipment_code;

-- name: DeleteFoodOwnRecipeEquipment :exec
DELETE FROM food_recipe_equipment
WHERE recipe_id = $1;

-- name: CopyFoodOwnRecipeEquipment :copyfrom
INSERT INTO food_recipe_equipment (recipe_id, equipment_code) VALUES ($1, $2);
