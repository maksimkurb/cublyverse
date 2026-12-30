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
INSERT INTO food_pantry_items (id, workspace_id, ingredient_id, name, qty, unit, level, location, expires_on, updated_by, unit_typed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, CASE WHEN sqlc.arg(unit_typed)::boolean THEN now() END)
ON CONFLICT (id) DO NOTHING;

-- name: AdjustFoodPantryQty :one
-- Atomic relative change, never below zero; reaching zero marks the item out,
-- and a positive quantity brings an out item back.
UPDATE food_pantry_items
SET qty        = greatest(0, coalesce(qty, 0) + sqlc.arg(delta)::double precision),
    level      = CASE WHEN greatest(0, coalesce(qty, 0) + sqlc.arg(delta)::double precision) = 0 THEN 'out'
                      WHEN level = 'out' THEN 'have'
                      ELSE level END,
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
    level      = CASE WHEN $3::double precision = 0 THEN 'out'
                      WHEN $3::double precision > 0 AND level = 'out' THEN 'have'
                      ELSE level END,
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
INSERT INTO food_shopping_manual (id, workspace_id, ingredient_id, name, qty, unit, added_by, origin)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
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

-- name: RenameFoodShoppingManual :execrows
UPDATE food_shopping_manual
SET name          = $3,
    ingredient_id = $4,
    updated_at    = now()
WHERE workspace_id = $1
  AND id = $2;

-- name: RenameFoodPurchase :execrows
UPDATE food_purchases
SET product_key = sqlc.arg(new_key)
WHERE workspace_id = $1
  AND product_key = sqlc.arg(old_key);

-- name: EnsureFoodPrefs :exec
-- Creates the settings row with the defaults of DESIGN §2 when it is missing,
-- so that a following SELECT ... FOR UPDATE has a row to lock.
INSERT INTO food_prefs (workspace_id, equipment)
VALUES ($1, '{stove,oven,blender,mixer}')
ON CONFLICT (workspace_id) DO NOTHING;

-- name: LockFoodPrefs :one
SELECT * FROM food_prefs
WHERE workspace_id = $1
FOR UPDATE;

-- name: UpdateFoodPrefs :exec
UPDATE food_prefs
SET timezone        = $2,
    equipment       = $3,
    meals           = $4,
    servings        = $5,
    weekday_max_min = $6,
    weekend_max_min = $7,
    cuisines_prefer = $8,
    cuisines_avoid  = $9,
    aisle_order     = $10,
    onboarded_at    = $11,
    breakfast_max_min = $12,
    agent_planner = $13,
    fiber_goal_g = $14,
    planner_instructions = $15,
    dinner_to_lunch = $16,
    updated_at      = now()
WHERE workspace_id = $1;

-- name: EnsureFoodMemberPrefs :exec
INSERT INTO food_member_prefs (workspace_id, user_id)
VALUES ($1, $2)
ON CONFLICT (workspace_id, user_id) DO NOTHING;

-- name: LockFoodMemberPrefs :one
SELECT * FROM food_member_prefs
WHERE workspace_id = $1
  AND user_id = $2
FOR UPDATE;

-- name: UpdateFoodMemberPrefs :exec
UPDATE food_member_prefs
SET allergens           = $3,
    never_ingredients   = $4,
    dislike_ingredients = $5,
    notes               = $6,
    notify              = $7,
    onboarded_at        = $8,
    updated_at          = now()
WHERE workspace_id = $1
  AND user_id = $2;

-- name: ListFoodEquipmentCodes :many
SELECT code FROM food_equipment
ORDER BY sort, code;

-- name: ListFoodCuisineCodes :many
SELECT code FROM food_cuisines
ORDER BY code;

-- name: ListExistingFoodIngredients :many
-- Which of the ids are confirmed ingredients of the reference table.
SELECT id FROM food_ingredients
WHERE id = ANY(sqlc.arg(ids)::uuid[])
  AND status = 'approved';

-- name: ListFoodMemberDiets :many
-- Allergies, "never eat" and "dislike" of every current member (the join with
-- workspace_members drops whoever left). notes and notify are not selected:
-- they belong to their owner.
SELECT m.user_id,
       u.display_name,
       coalesce(p.allergens, '{}')::text[]            AS allergens,
       coalesce(p.never_ingredients, '{}')::uuid[]    AS never_ingredients,
       coalesce(p.dislike_ingredients, '{}')::uuid[]  AS dislike_ingredients
FROM workspace_members m
JOIN users u ON u.id = m.user_id
LEFT JOIN food_member_prefs p
       ON p.workspace_id = m.workspace_id
      AND p.user_id = m.user_id
WHERE m.workspace_id = $1
ORDER BY m.created_at, u.id;

-- name: DeleteFoodMemberPrefs :execrows
DELETE FROM food_member_prefs
WHERE workspace_id = $1
  AND user_id = $2;

-- name: DeleteFoodMemberFeedback :execrows
DELETE FROM food_recipe_feedback
WHERE workspace_id = $1
  AND user_id = $2;
