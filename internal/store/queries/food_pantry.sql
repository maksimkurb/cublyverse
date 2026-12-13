-- name: ListFoodPantryItems :many
SELECT * FROM food_pantry_items
WHERE workspace_id = $1
ORDER BY location, lower(name), id;

-- name: DeleteFoodPantryItem :execrows
DELETE FROM food_pantry_items
WHERE workspace_id = $1
  AND id = $2;

-- name: UpdateFoodPantryItem :one
-- Changes the fields that are asked for. The set_* flags tell "set to the
-- value (which may be NULL)" from "leave as it is". A quantity of zero marks
-- the row out; a positive one brings an out row back unless a level is given.
UPDATE food_pantry_items
SET name          = coalesce(sqlc.narg(name)::text, name),
    ingredient_id = CASE WHEN sqlc.arg(set_ingredient)::boolean THEN sqlc.narg(ingredient_id)::uuid ELSE ingredient_id END,
    qty           = CASE WHEN sqlc.arg(set_qty)::boolean THEN sqlc.narg(qty)::double precision ELSE qty END,
    unit          = CASE WHEN sqlc.arg(set_unit)::boolean THEN sqlc.narg(unit)::text ELSE unit END,
    expires_on    = CASE WHEN sqlc.arg(set_expires)::boolean THEN sqlc.narg(expires_on)::date ELSE expires_on END,
    location      = coalesce(sqlc.narg(location)::text, location),
    level         = CASE
                      WHEN sqlc.arg(set_qty)::boolean AND sqlc.narg(qty)::double precision = 0 THEN 'out'
                      WHEN sqlc.narg(level)::text IS NOT NULL THEN sqlc.narg(level)::text
                      WHEN sqlc.arg(set_qty)::boolean AND sqlc.narg(qty)::double precision > 0 AND level = 'out' THEN 'have'
                      ELSE level END,
    updated_by    = sqlc.narg(updated_by)::uuid,
    updated_at    = now()
WHERE workspace_id = sqlc.arg(workspace_id)
  AND id = sqlc.arg(id)
RETURNING *;

-- name: FoodIngredientsByIDs :many
-- What the pantry and the "at home" check need to know about ingredients.
SELECT id, name, aisle, staple, status, default_shelf_days, piece_grams, ml_grams, unit_grams
FROM food_ingredients
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: FoodVisibleRecipeServings :many
-- Recipes of the catalogue or of the space among the ids, with their portions.
SELECT id, servings
FROM food_recipes
WHERE id = ANY(sqlc.arg(ids)::uuid[])
  AND (workspace_id = sqlc.arg(workspace_id) OR workspace_id IS NULL);

-- name: FoodRecipeHaveLines :many
-- Ingredient lines of visible recipes with the weights needed to compare them
-- with what is at home.
SELECT ri.recipe_id, ri.pos, ri.ingredient_id, ri.qty, ri.unit, ri.grams, ri.optional,
       coalesce(i.staple, false)::boolean AS staple,
       i.piece_grams, i.ml_grams, i.unit_grams
FROM food_recipe_ingredients ri
JOIN food_recipes r ON r.id = ri.recipe_id
LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id
WHERE ri.recipe_id = ANY(sqlc.arg(ids)::uuid[])
  AND (r.workspace_id = sqlc.arg(workspace_id) OR r.workspace_id IS NULL)
ORDER BY ri.recipe_id, ri.pos;

-- name: ListFoodPantryItemsForUpdate :many
-- The write-off rows of F6-4, locking them: a concurrent "Дома" change waits
-- for the cooked transaction, so the check and the deduction are atomic.
SELECT * FROM food_pantry_items
WHERE workspace_id = $1
  AND id = ANY(sqlc.arg(ids)::uuid[])
FOR UPDATE;
