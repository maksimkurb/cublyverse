-- name: LockFoodPantryItems :many
-- Every "Дома" row of the space, locked: an assistant update reads the rows,
-- decides and writes in one transaction.
SELECT * FROM food_pantry_items
WHERE workspace_id = $1
ORDER BY location, lower(name), id
FOR UPDATE;

-- name: CreateFoodPantryBatch :one
INSERT INTO food_pantry_batches (workspace_id, user_id, changes)
VALUES ($1, $2, $3)
RETURNING id;

-- name: GetFoodPantryBatchForUpdate :one
SELECT * FROM food_pantry_batches
WHERE workspace_id = $1
  AND id = $2
FOR UPDATE;

-- name: MarkFoodPantryBatchUndone :exec
UPDATE food_pantry_batches
SET undone_at = now()
WHERE workspace_id = $1
  AND id = $2;

-- name: DeleteFoodPantryBatchesBefore :exec
DELETE FROM food_pantry_batches
WHERE workspace_id = $1
  AND created_at < $2;

-- name: RestoreFoodPantryItem :execrows
-- Puts a removed row back with its id. A reference that no longer exists
-- (merged ingredient, undone purchase) is dropped instead of failing.
INSERT INTO food_pantry_items (id, workspace_id, ingredient_id, name, qty, unit, level, location, expires_on, purchase_id, updated_by)
VALUES (
    sqlc.arg(id), sqlc.arg(workspace_id),
    (SELECT i.id FROM food_ingredients i WHERE i.id = sqlc.narg(ingredient_id)::uuid),
    sqlc.arg(name), sqlc.narg(qty), sqlc.narg(unit), sqlc.arg(level), sqlc.arg(location), sqlc.narg(expires_on),
    (SELECT p.id FROM food_purchases p WHERE p.id = sqlc.narg(purchase_id)::uuid AND p.workspace_id = sqlc.arg(workspace_id)),
    sqlc.narg(updated_by)
)
ON CONFLICT (id) DO NOTHING;
