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
       e.cook_mode,
       e.leftover_of,
       e.status,
       e.version,
       e.alternatives,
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
-- dish, leftover links are cleared: F5-4 rebuilds them on top when asked).
-- The caller compared the version while holding the row lock from
-- GetFoodPlanEntry.
UPDATE food_plan_entries
SET recipe_id      = $2,
    title_snapshot = $3,
    servings       = $4,
    cook_mode      = 'cook',
    leftover_of    = NULL,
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

-- name: CreateFoodPlanLeftover :one
-- A leftover of a cooked dish (F5-4, "варим ещё на N дней"): the same meal of
-- a later day in the same week, pointing at the cooked entry. A concurrent
-- insert of the same slot waits for the first transaction on the unique key;
-- the caller treats the violation as "slot taken" and skips the day.
INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings, cook_mode, leftover_of, updated_by)
VALUES ($1, $2, $3, $4, $5, $6, 'leftover', $7, $8)
RETURNING *;

-- name: ListFoodPlanLeftovers :many
-- Every leftover of a cooked entry, oldest day first, locking them for a
-- servings change, a promotion or a rebuild (F5-4).
SELECT * FROM food_plan_entries
WHERE workspace_id = $1
  AND leftover_of = $2
ORDER BY day
FOR UPDATE;

-- name: DeleteFoodPlanLeftover :execrows
-- Deletes one leftover of a cooked dish (F5-2): the planner recreates the
-- leftovers of a replaced cook on the days it reuses, the rest are promoted
-- by PromoteFoodPlanLeftovers.
DELETE FROM food_plan_entries
WHERE workspace_id = $1
  AND id = $2
  AND leftover_of = $3;

-- name: PromoteFoodPlanLeftover :exec
-- Turns one leftover past the new cook-ahead into an ordinary dish (F5-4):
-- it keeps its servings, status and day, only the link is cleared.
UPDATE food_plan_entries
SET cook_mode   = 'cook',
    leftover_of = NULL,
    version     = version + 1,
    updated_at  = now()
WHERE workspace_id = $1
  AND id = $2
  AND leftover_of = $3;

-- name: PromoteFoodPlanLeftovers :execrows
-- Turns the leftovers of a removed or replaced cooked dish into ordinary
-- dishes (DESIGN §6): they keep their servings, status and day, only the
-- link is cleared. Shared with the skip of F6-4 through PromoteLeftoversTx.
UPDATE food_plan_entries
SET cook_mode   = 'cook',
    leftover_of = NULL,
    version     = version + 1,
    updated_at  = now()
WHERE workspace_id = $1
  AND leftover_of = $2;

-- name: SetFoodPlanLeftoverServings :execrows
-- Follows a servings change of the cooked dish: every leftover keeps the
-- portions of one day (F5-4).
UPDATE food_plan_entries
SET servings   = $3,
    version    = version + 1,
    updated_at = now()
WHERE workspace_id = $1
  AND leftover_of = $2;

-- name: SetFoodPlanEntryAlternatives :one
-- Stores the ready-made swap options of a slot (recipe ids as a JSON array,
-- best first). The caller holds the row lock from GetFoodPlanEntry when it
-- also changes the dish; a backfill on read updates without a version bump.
UPDATE food_plan_entries
SET alternatives = $2,
    updated_at   = now()
WHERE id = $1
RETURNING *;

-- name: BackfillFoodPlanEntryAlternatives :execrows
-- The background backfill works from an older read, so it only fills a slot
-- that still has no options and still holds the dish they were ranked for.
UPDATE food_plan_entries
SET alternatives = $3,
    updated_at   = now()
WHERE id = $1
  AND recipe_id = $2
  AND alternatives = '[]'::jsonb;

-- name: SetFoodPlanEntryServings :one
-- Rescales the portions of an entry without bumping its version: the scaling
-- is part of the same client request that created the dish, so the client
-- sees a single change (F5-4).
UPDATE food_plan_entries
SET servings   = $2,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: ListFoodPlanSlotDays :many
-- Days of the week range that already hold the meal: the cook-ahead of F5-4
-- skips them when it looks for empty slots.
SELECT day FROM food_plan_entries
WHERE workspace_id = $1
  AND slot = $2
  AND day > $3
  AND day <= $4;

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

-- name: SetFoodPlanEntryStatus :one
-- A slot mark of F6-4 (cooked, skipped, back to planned): the status changes
-- and the version grows, so clients holding the entry see 409 plan_changed on
-- their next write. The caller holds the row lock from GetFoodPlanEntry.
UPDATE food_plan_entries
SET status     = $2,
    version    = version + 1,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: MoveFoodPlanEntry :one
-- A move of a skipped entry of F6-4: the slot and the status (back to
-- planned) change and the version grows. A concurrent move into the same
-- slot waits for the first transaction on the unique key; the caller treats
-- the violation as "slot taken".
UPDATE food_plan_entries
SET day        = $2,
    slot       = $3,
    status     = 'planned',
    version    = version + 1,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: FoodEquipmentNames :many
-- Human readable names of equipment codes for the "no equipment" warning.
SELECT code, name FROM food_equipment
WHERE code = ANY(sqlc.arg(codes)::text[]);
