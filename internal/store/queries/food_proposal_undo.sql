-- Undo of applied proposals (docs/food/DESIGN.md §7): the recorded changes of
-- an apply and the queries that put rows back.

-- name: SetFoodProposalUndo :one
UPDATE food_proposals
SET undo = $3,
    updated_at = now()
WHERE id = $1
  AND workspace_id = $2
RETURNING *;

-- name: MarkFoodProposalUndone :one
UPDATE food_proposals
SET status = $3,
    personal_status = $4,
    undo = $5,
    undo_result = $6,
    updated_at = now()
WHERE id = $1
  AND workspace_id = $2
RETURNING *;

-- name: LockFoodShoppingManual :many
SELECT * FROM food_shopping_manual
WHERE workspace_id = $1
ORDER BY created_at, id
FOR UPDATE;

-- name: LockFoodShoppingOverride :one
SELECT * FROM food_shopping_overrides
WHERE workspace_id = $1
  AND product_key = $2
FOR UPDATE;

-- name: RestoreFoodShoppingManual :exec
-- Puts a removed line back with its id. A reference that no longer exists
-- (merged ingredient, deleted user) is dropped instead of failing.
INSERT INTO food_shopping_manual (id, workspace_id, ingredient_id, name, qty, unit, added_by, origin, created_at, updated_at)
VALUES (
    sqlc.arg(id), sqlc.arg(workspace_id),
    (SELECT i.id FROM food_ingredients i WHERE i.id = sqlc.narg(ingredient_id)::uuid),
    sqlc.arg(name), sqlc.narg(qty), sqlc.narg(unit),
    (SELECT u.id FROM users u WHERE u.id = sqlc.narg(added_by)::uuid),
    sqlc.arg(origin), sqlc.arg(created_at), sqlc.arg(updated_at)
)
ON CONFLICT (id) DO NOTHING;

-- name: RestoreFoodPurchase :exec
-- Puts a cleared bought mark back with its id and time, so the "Дома" rows of
-- the purchase still count as untouched.
INSERT INTO food_purchases (id, workspace_id, product_key, qty, unit, bought_by, bought_at)
VALUES (
    sqlc.arg(id), sqlc.arg(workspace_id), sqlc.arg(product_key), sqlc.narg(qty), sqlc.narg(unit),
    (SELECT u.id FROM users u WHERE u.id = sqlc.narg(bought_by)::uuid),
    sqlc.arg(bought_at)
)
ON CONFLICT DO NOTHING;

-- name: RelinkFoodPantryPurchase :exec
-- The "Дома" rows lost their purchase when the mark was cleared; updated_at
-- stays, a relink is not an edit.
UPDATE food_pantry_items
SET purchase_id = sqlc.arg(purchase_id)
WHERE workspace_id = sqlc.arg(workspace_id)
  AND id = ANY(sqlc.arg(ids)::uuid[])
  AND purchase_id IS NULL;

-- name: RestoreFoodPlanEntry :exec
-- Writes a slot back as it was before a proposal changed it.
UPDATE food_plan_entries
SET recipe_id      = (SELECT r.id FROM food_recipes r WHERE r.id = sqlc.narg(recipe_id)::uuid),
    title_snapshot = sqlc.arg(title_snapshot),
    servings       = sqlc.arg(servings),
    -- A leftover whose cooked dish is gone comes back as an ordinary dish.
    cook_mode      = CASE
        WHEN sqlc.narg(leftover_of)::uuid IS NOT NULL
             AND NOT EXISTS (SELECT 1 FROM food_plan_entries c WHERE c.id = sqlc.narg(leftover_of)::uuid)
        THEN 'cook'
        ELSE sqlc.arg(cook_mode)::text
    END,
    leftover_of    = (SELECT e.id FROM food_plan_entries e WHERE e.id = sqlc.narg(leftover_of)::uuid),
    status         = sqlc.arg(status),
    alternatives   = sqlc.arg(alternatives),
    version        = version + 1,
    updated_by     = sqlc.narg(updated_by),
    updated_at     = now()
WHERE food_plan_entries.workspace_id = sqlc.arg(workspace_id)
  AND food_plan_entries.id = sqlc.arg(id);

-- name: InsertFoodPlanEntryWithID :execrows
-- Puts a cleared slot back with its id, so its leftovers can point at it
-- again. A slot taken meanwhile is left alone.
INSERT INTO food_plan_entries (id, workspace_id, day, slot, recipe_id, title_snapshot, servings, cook_mode, leftover_of, status, alternatives, updated_by)
VALUES (
    sqlc.arg(id), sqlc.arg(workspace_id), sqlc.arg(day), sqlc.arg(slot),
    (SELECT r.id FROM food_recipes r WHERE r.id = sqlc.narg(recipe_id)::uuid),
    sqlc.arg(title_snapshot), sqlc.arg(servings), sqlc.arg(cook_mode),
    (SELECT e.id FROM food_plan_entries e WHERE e.id = sqlc.narg(leftover_of)::uuid),
    sqlc.arg(status), sqlc.arg(alternatives), sqlc.narg(updated_by)
)
ON CONFLICT DO NOTHING;

-- name: RelinkFoodPlanLeftover :exec
-- Turns a promoted dish back into the leftover of the restored cook, when it
-- still is the ordinary dish the promotion made.
UPDATE food_plan_entries
SET cook_mode   = 'leftover',
    leftover_of = sqlc.arg(leftover_of),
    version     = version + 1,
    updated_at  = now()
WHERE workspace_id = sqlc.arg(workspace_id)
  AND id = sqlc.arg(id)
  AND cook_mode = 'cook'
  AND leftover_of IS NULL
  AND recipe_id IS NOT DISTINCT FROM sqlc.narg(recipe_id)::uuid;
