-- Sent food notifications (docs/food/DESIGN.md §8, story F12-1): one row per
-- member, kind and local send date, so a repeated run never sends twice.

-- name: ListFoodNotifyCandidates :many
-- Every current member of a food space with their time zone and raw notify
-- settings. A missing member-prefs row means the defaults (everything off);
-- the scheduler skips it. notes are never selected: they belong to their owner.
SELECT m.workspace_id,
       m.user_id,
       COALESCE(fp.timezone, 'Europe/Moscow')::text AS timezone,
       p.notify AS notify
FROM workspace_members m
JOIN workspaces w ON w.id = m.workspace_id AND w.app = 'food'
LEFT JOIN food_member_prefs p ON p.workspace_id = m.workspace_id AND p.user_id = m.user_id
LEFT JOIN food_prefs fp ON fp.workspace_id = m.workspace_id
ORDER BY m.workspace_id, m.user_id;

-- name: ExistsFoodNotificationSent :one
SELECT EXISTS(
    SELECT 1 FROM food_notifications_sent
    WHERE workspace_id = $1
      AND user_id = $2
      AND kind = $3
      AND for_date = $4
);

-- name: InsertFoodNotificationSent :execrows
INSERT INTO food_notifications_sent (workspace_id, user_id, kind, for_date)
VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: ListFoodPlanDayTitles :many
-- Titles of the entries standing on one day; the morning message lists them.
SELECT title_snapshot, status, cook_mode FROM food_plan_entries
WHERE workspace_id = $1
  AND day = $2
ORDER BY slot;

-- name: CountFoodPlanWeekEntries :one
-- Whether the week has any entry at all; an empty week sends nothing.
SELECT count(*) FROM food_plan_entries
WHERE workspace_id = $1
  AND day >= $2
  AND day <= $3;

-- name: ListFoodNotifyCookRecipes :many
-- Recipe ids of the planned cook entries of the day range; the morning message
-- matches the freezer rows against their ingredients.
SELECT DISTINCT recipe_id FROM food_plan_entries
WHERE workspace_id = $1
  AND day >= $2
  AND day <= $3
  AND status = 'planned'
  AND cook_mode = 'cook'
  AND recipe_id IS NOT NULL;

-- name: ListFoodFreezerNames :many
-- Names of the freezer rows with a recognised ingredient; unrecognised rows
-- never match a dish.
SELECT ingredient_id, name FROM food_pantry_items
WHERE workspace_id = $1
  AND location = 'freezer'
  AND ingredient_id IS NOT NULL;
