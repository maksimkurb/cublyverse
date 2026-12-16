-- The computed "Купить" list (docs/food/DESIGN.md §5, story F6-2): the list
-- itself is never stored, only the facts (plan, pantry, manual lines,
-- overrides, purchases). These queries read one week for shopping.Build.

-- name: ListFoodShoppingPlanLines :many
-- Ingredient lines of the dishes standing in the week, with the weights that
-- put amounts in different units on the same scale and the catalogue data of
-- the product. Only entries with status planned and cook_mode cook are listed:
-- leftovers, cooked and skipped never go to the list.
SELECT e.recipe_id,
       e.title_snapshot,
       e.servings AS entry_servings,
       r.servings AS recipe_servings,
       ri.ingredient_id,
       ri.raw,
       ri.qty,
       ri.unit,
       ri.grams,
       ri.optional,
       coalesce(i.staple, false)::boolean AS staple,
       i.piece_grams,
       i.ml_grams,
       i.unit_grams,
       i.name AS ingredient_name,
       i.aisle AS ingredient_aisle
FROM food_plan_entries e
JOIN food_recipes r ON r.id = e.recipe_id
JOIN food_recipe_ingredients ri ON ri.recipe_id = r.id
LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id
WHERE e.workspace_id = $1
  AND e.day >= $2
  AND e.day <= $3
  AND e.status = 'planned'
  AND e.cook_mode = 'cook'
  AND e.recipe_id IS NOT NULL
ORDER BY e.day, e.slot, ri.pos;

-- name: ListFoodShoppingManual :many
-- Hand-added lines of the week with the display name of who added them (empty
-- when the user is gone).
SELECT m.id,
       m.week,
       m.ingredient_id,
       m.name,
       m.qty,
       m.unit,
       m.added_by,
       coalesce(u.display_name, '') AS added_by_name,
       m.origin
FROM food_shopping_manual m
LEFT JOIN users u ON u.id = m.added_by
WHERE m.workspace_id = $1
  AND m.week = $2
ORDER BY m.created_at, m.id;

-- name: DeleteFoodShoppingManual :execrows
DELETE FROM food_shopping_manual
WHERE workspace_id = $1
  AND id = $2;

-- name: ListFoodShoppingOverrides :many
SELECT * FROM food_shopping_overrides
WHERE workspace_id = $1
  AND week = $2;

-- name: UpsertFoodShoppingOverride :one
INSERT INTO food_shopping_overrides (workspace_id, week, product_key, qty, unit, hidden)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (workspace_id, week, product_key)
DO UPDATE SET qty = excluded.qty,
              unit = excluded.unit,
              hidden = excluded.hidden,
              updated_at = now()
RETURNING *;

-- name: DeleteFoodShoppingOverride :execrows
DELETE FROM food_shopping_overrides
WHERE workspace_id = $1
  AND week = $2
  AND product_key = $3;

-- name: ListFoodPurchases :many
SELECT * FROM food_purchases
WHERE workspace_id = $1
  AND week = $2;

-- name: GetFoodPurchase :one
-- One week's purchase of a product, if it is marked bought.
SELECT * FROM food_purchases
WHERE workspace_id = $1
  AND week = $2
  AND product_key = $3;

-- name: UpsertFoodPurchase :one
-- Marks the product bought with the quantity of the shopping row. A second
-- mark (two clients tapping "bought") rewrites the quantity but keeps the
-- first bought_at, so the "Дома" row still counts as untouched. Bought rows
-- are read back by ListFoodPurchases for shopping.Build.
INSERT INTO food_purchases (workspace_id, week, product_key, qty, unit, bought_by)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (workspace_id, week, product_key)
DO UPDATE SET qty = excluded.qty,
              unit = excluded.unit
RETURNING *;

-- name: DeleteFoodPurchase :one
-- Takes the mark back, returning the purchase so the caller can tell an
-- untouched "Дома" row (updated_at not after bought_at) from an edited one.
DELETE FROM food_purchases
WHERE workspace_id = $1
  AND week = $2
  AND product_key = $3
RETURNING id, bought_at;

-- name: ListFoodPantryByPurchase :many
-- The "Дома" rows made by one purchase (normally one; see the story F6-3).
SELECT * FROM food_pantry_items
WHERE workspace_id = $1
  AND purchase_id = $2;

-- name: CreateFoodPantryFromPurchase :one
-- The "Дома" row of a purchase: level have, the bought quantity, the place by
-- the aisle of the product and the date from its default shelf life. The
-- caller computed every value in Go; nothing is fixed up afterwards. A second
-- mark finds the row made by the first through ListFoodPantryByPurchase and
-- does not reach this insert, so two clients make a single row.
INSERT INTO food_pantry_items (workspace_id, ingredient_id, name, qty, unit, level, location, expires_on, purchase_id, updated_by)
VALUES ($1, $2, $3, $4, $5, 'have', $6, $7, $8, $9)
RETURNING *;

-- name: ClearEditedFoodPantryPurchase :execrows
-- Keeps a "Дома" row changed after the purchase but forgets the purchase, so
-- taking the mark back does not delete the edits. Untouched rows (updated_at
-- not after bought_at) are left for the delete below.
UPDATE food_pantry_items
SET purchase_id = NULL,
    updated_at = now()
WHERE workspace_id = $1
  AND purchase_id = $2
  AND updated_at > $3;

-- name: DeleteUntouchedFoodPantryByPurchase :execrows
-- Removes the "Дома" rows of a purchase that nobody changed since.
DELETE FROM food_pantry_items
WHERE workspace_id = $1
  AND purchase_id = $2
  AND NOT (updated_at > $3);

-- name: ListFoodAisles :many
SELECT code, name, sort FROM food_aisles
ORDER BY sort, code;

-- name: DeleteFoodShoppingManualForWeek :execrows
-- «Очистить список»: every explicit line of the week goes.
DELETE FROM food_shopping_manual
WHERE workspace_id = $1
  AND week = $2;

-- name: DeleteFoodShoppingOverridesForWeek :execrows
DELETE FROM food_shopping_overrides
WHERE workspace_id = $1
  AND week = $2;

-- name: DeleteFoodPurchasesForWeek :execrows
-- Bought marks go too, so a product added again starts clean. The "Дома"
-- rows the purchases made stay in the pantry.
DELETE FROM food_purchases
WHERE workspace_id = $1
  AND week = $2;
