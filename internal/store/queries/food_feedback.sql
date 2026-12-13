-- Ratings, "never suggest" marks and favourites of one food space
-- (DESIGN §2, F3-3). stars and never_suggest are visible to every member;
-- reason and note only to their author, so the member list below never
-- selects them. Membership joins drop whoever left, so a leaver's marks stop
-- applying without an extra cleanup (the F4-1 hook deletes their rows too).

-- name: UpsertFoodFeedback :one
-- The caller's whole feedback row: PUT replaces it, so every column is
-- written.
INSERT INTO food_recipe_feedback (workspace_id, recipe_id, user_id, stars, never_suggest, reason, note)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (workspace_id, recipe_id, user_id) DO UPDATE
SET stars         = EXCLUDED.stars,
    never_suggest = EXCLUDED.never_suggest,
    reason        = EXCLUDED.reason,
    note          = EXCLUDED.note,
    updated_at    = now()
RETURNING *;

-- name: DeleteFoodFeedback :execrows
DELETE FROM food_recipe_feedback
WHERE workspace_id = $1
  AND recipe_id = $2
  AND user_id = $3;

-- name: GetFoodFeedback :one
-- The caller's own row with everything, including reason and note.
SELECT f.*, u.display_name
FROM food_recipe_feedback f
JOIN users u ON u.id = f.user_id
WHERE f.workspace_id = $1
  AND f.recipe_id = $2
  AND f.user_id = $3;

-- name: ListFoodRecipeFeedback :many
-- What every member may see: the author, the stars and the "never suggest"
-- mark of the current members. reason and note are not selected.
SELECT f.user_id, u.display_name, f.stars, f.never_suggest, f.updated_at
FROM food_recipe_feedback f
JOIN workspace_members m
  ON m.workspace_id = f.workspace_id
 AND m.user_id = f.user_id
JOIN users u ON u.id = f.user_id
WHERE f.workspace_id = $1
  AND f.recipe_id = $2
ORDER BY m.created_at, u.id;

-- name: RecipeHasIngredient :one
-- Whether the recipe names the reference ingredient in a recognised line:
-- "dislike X" only accepts X from the recipe's own ingredients.
SELECT EXISTS(
    SELECT 1
    FROM food_recipe_ingredients
    WHERE recipe_id = $1
      AND ingredient_id = $2
);

-- name: UpsertFoodFavorite :exec
-- A favourite is shared by the whole space (one row per recipe); a repeated
-- PUT keeps the first author.
INSERT INTO food_favorites (workspace_id, recipe_id, added_by)
VALUES ($1, $2, $3)
ON CONFLICT (workspace_id, recipe_id) DO NOTHING;

-- name: DeleteFoodFavorite :execrows
DELETE FROM food_favorites
WHERE workspace_id = $1
  AND recipe_id = $2;

-- name: GetFoodFavorite :one
SELECT * FROM food_favorites
WHERE workspace_id = $1
  AND recipe_id = $2;
