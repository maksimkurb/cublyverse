-- Dictionary resolutions proposed by the LLM (F2-10, docs/food/DESIGN.md §3
-- "Разбор ингредиентов"). The resolver reads the most frequent unresolved
-- names (FoodTopUnmatched in food_import.sql), asks the model, validates the
-- whole answer in memory and writes the outcome in one transaction: mappings
-- to approved ingredients and new draft ingredients, plus the daily budget
-- row. Nothing is ever fixed up afterwards: the next `food import run`
-- picks the new synonyms up.

-- name: FoodResolveDayNames :one
-- How many unmatched names were already sent to the model on the given day.
SELECT coalesce((SELECT names FROM food_resolve_runs WHERE day = $1), 0)::bigint AS names;

-- name: FoodAddResolveNames :exec
-- Adds sent names to the daily budget row, creating it on the first pass of
-- the day.
INSERT INTO food_resolve_runs (day, names)
VALUES ($1, $2)
ON CONFLICT (day) DO UPDATE SET names = food_resolve_runs.names + excluded.names;

-- name: FoodAisleCodes :many
-- Every aisle code, to validate a draft ingredient against.
SELECT code FROM food_aisles
ORDER BY code;

-- name: FoodAllIngredientNames :many
-- Every ingredient name and synonym, any status: a draft must not collide
-- with them and a mapping must name an approved one.
SELECT id, name, synonyms, status FROM food_ingredients
ORDER BY id;

-- name: FoodInsertDraftIngredient :one
-- Stores one validated draft proposal of the model. The id returns to link
-- the resolved unmatched rows at it.
INSERT INTO food_ingredients (name, synonyms, aisle, protein_kind, staple, spicy,
                              allergens, piece_grams, ml_grams, default_shelf_days, status)
VALUES (sqlc.arg(name), sqlc.arg(synonyms)::text[], sqlc.arg(aisle), sqlc.arg(protein_kind),
        sqlc.arg(staple), sqlc.arg(spicy), sqlc.arg(allergens)::text[],
        sqlc.narg(piece_grams), sqlc.narg(ml_grams), sqlc.narg(default_shelf_days), 'draft')
RETURNING id;

-- name: FoodResolveUnmatched :exec
-- Points resolved unmatched names at their ingredients: approved ones for
-- mappings, the fresh drafts for new ingredients. The two arrays pair up by
-- position.
UPDATE food_ingredient_unmatched AS u SET resolved_ingredient_id = v.id
FROM (SELECT unnest(sqlc.arg(raw_norms)::text[]) AS raw_norm, unnest(sqlc.arg(ids)::uuid[]) AS id) AS v
WHERE u.raw_norm = v.raw_norm;
