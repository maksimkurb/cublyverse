-- name: GetFoodPrefs :one
-- The shared settings of a food space; no row means the defaults.
SELECT * FROM food_prefs
WHERE workspace_id = $1;

-- name: GetFoodMemberPrefs :one
-- The personal settings of one member; no row means the defaults.
SELECT * FROM food_member_prefs
WHERE workspace_id = $1
  AND user_id = $2;

-- name: ListFamiliarFoodCuisines :many
-- Default of food_prefs.cuisines_prefer.
SELECT code FROM food_cuisines
WHERE familiar
ORDER BY code;

-- name: ListFoodAisleCodes :many
-- Default of food_prefs.aisle_order.
SELECT code FROM food_aisles
ORDER BY sort, code;

-- name: RecordFoodOp :execrows
-- Remembers an applied operation. Zero rows means the op_id was seen before;
-- a concurrent insert of the same op_id waits for the first transaction.
INSERT INTO food_applied_ops (workspace_id, op_id, kind)
VALUES ($1, $2, $3)
ON CONFLICT (workspace_id, op_id) DO NOTHING;

-- name: GetFoodOpKind :one
SELECT kind FROM food_applied_ops
WHERE workspace_id = $1
  AND op_id = $2;

-- name: DeleteFoodOpsBefore :execrows
DELETE FROM food_applied_ops
WHERE applied_at < $1;

-- name: GetFoodPantryItem :one
SELECT * FROM food_pantry_items
WHERE workspace_id = $1
  AND id = $2;

-- name: CreateFoodPantryItem :execrows
-- The id comes from the client, so a retried creation finds the row it made.
INSERT INTO food_pantry_items (id, workspace_id, ingredient_id, name, qty, unit, level, location, expires_on, updated_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (id) DO NOTHING;

-- name: AdjustFoodPantryQty :one
-- Atomic relative change, never below zero; reaching zero marks the item out.
UPDATE food_pantry_items
SET qty        = greatest(0, coalesce(qty, 0) + sqlc.arg(delta)::double precision),
    level      = CASE WHEN greatest(0, coalesce(qty, 0) + sqlc.arg(delta)::double precision) = 0
                      THEN 'out' ELSE level END,
    updated_by = $3,
    updated_at = now()
WHERE workspace_id = $1
  AND id = $2
RETURNING *;

-- name: SetFoodPantryLevel :one
-- A mark: the last write wins.
UPDATE food_pantry_items
SET level      = $3,
    updated_by = $4,
    updated_at = now()
WHERE workspace_id = $1
  AND id = $2
RETURNING *;

-- name: SetFoodPantryQty :one
UPDATE food_pantry_items
SET qty        = $3,
    updated_by = $4,
    updated_at = now()
WHERE workspace_id = $1
  AND id = $2
RETURNING *;

-- name: PatchFoodPantryItem :one
UPDATE food_pantry_items
SET name       = coalesce(sqlc.narg(name)::text, name),
    location   = coalesce(sqlc.narg(location)::text, location),
    updated_by = $3,
    updated_at = now()
WHERE workspace_id = $1
  AND id = $2
RETURNING *;

-- name: GetFoodShoppingManual :one
SELECT * FROM food_shopping_manual
WHERE workspace_id = $1
  AND id = $2;

-- name: CreateFoodShoppingManual :execrows
INSERT INTO food_shopping_manual (id, workspace_id, week, ingredient_id, name, qty, unit, added_by, origin)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (id) DO NOTHING;

-- name: AdjustFoodShoppingManualQty :one
UPDATE food_shopping_manual
SET qty        = greatest(0, coalesce(qty, 0) + sqlc.arg(delta)::double precision),
    updated_at = now()
WHERE workspace_id = $1
  AND id = $2
RETURNING *;

-- name: SetFoodShoppingManualQty :one
UPDATE food_shopping_manual
SET qty        = $3,
    updated_at = now()
WHERE workspace_id = $1
  AND id = $2
RETURNING *;
