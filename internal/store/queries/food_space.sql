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
