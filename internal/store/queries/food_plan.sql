-- Week plan of a food space (docs/food/DESIGN.md §2, story F5-1): one dish
-- per day and slot, and comments on days and slots.

-- name: ListFoodPlanEntries :many
-- Every entry of the week with the dish data the week view needs (labels and
-- protein for the summary, allergens for unsafe_for). recipe_* and
-- source_enabled are NULL when the recipe is gone.
SELECT e.id,
       e.day,
       e.slot,
       e.recipe_id,
       e.title_snapshot,
       e.servings,
       e.status,
       e.version,
       r.labels        AS recipe_labels,
       r.protein_kind  AS recipe_protein,
       r.allergens     AS recipe_allergens,
       r.all_matched   AS recipe_all_matched,
       s.enabled       AS source_enabled
FROM food_plan_entries e
LEFT JOIN food_recipes r ON r.id = e.recipe_id
LEFT JOIN food_sources s ON s.code = r.source
WHERE e.workspace_id = $1
  AND e.day >= $2
  AND e.day <= $3
ORDER BY e.day, e.slot;

-- name: GetFoodPlanEntry :one
-- One slot, locking it for an update or a delete. Dish data comes from the
-- recipe queries instead of a join, because FOR UPDATE cannot lock the
-- nullable side of an outer join.
SELECT * FROM food_plan_entries
WHERE workspace_id = $1
  AND day = $2
  AND slot = $3
FOR UPDATE;

-- name: CreateFoodPlanEntry :one
-- A fresh dish in an empty slot; a concurrent insert of the same slot waits
-- for the first transaction on the unique key.
INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings, updated_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: UpdateFoodPlanEntry :one
-- Replaces the dish of a slot (the status returns to planned for the new
-- dish; F5-4 adds leftover handling on top). The caller compared the version
-- while holding the row lock from GetFoodPlanEntry.
UPDATE food_plan_entries
SET recipe_id      = $2,
    title_snapshot = $3,
    servings       = $4,
    status         = 'planned',
    version        = version + 1,
    updated_by     = $5,
    updated_at     = now()
WHERE id = $1
RETURNING *;

-- name: DeleteFoodPlanEntry :execrows
DELETE FROM food_plan_entries
WHERE workspace_id = $1
  AND day = $2
  AND slot = $3;

-- name: ListFoodPlanComments :many
-- Comments of the week, oldest first, with the author name (empty when the
-- user is gone).
SELECT c.id,
       c.day,
       c.slot,
       c.text,
       c.user_id,
       coalesce(u.display_name, '') AS display_name,
       c.created_at
FROM food_plan_comments c
LEFT JOIN users u ON u.id = c.user_id
WHERE c.workspace_id = $1
  AND c.day >= $2
  AND c.day <= $3
ORDER BY c.created_at, c.id;

-- name: CreateFoodPlanComment :one
INSERT INTO food_plan_comments (workspace_id, day, slot, user_id, text)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: DeleteFoodPlanComment :execrows
DELETE FROM food_plan_comments
WHERE workspace_id = $1
  AND id = $2;

-- name: FoodEquipmentNames :many
-- Human readable names of equipment codes for the "no equipment" warning.
SELECT code, name FROM food_equipment
WHERE code = ANY(sqlc.arg(codes)::text[]);
