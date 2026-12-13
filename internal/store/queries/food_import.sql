-- name: FoodExistingRecipes :many
-- The catalogue recipes of one source among the given source ids, with the
-- hash the importer compares against.
SELECT id, source_id, content_hash
FROM food_recipes
WHERE source = sqlc.arg(source)::text
  AND workspace_id IS NULL
  AND source_id = ANY(sqlc.arg(source_ids)::text[]);

-- name: FoodCopyRecipes :copyfrom
INSERT INTO food_recipes (
    id, source, source_id, source_url, source_lastmod, content_hash,
    views, likes, title, description, course, source_rubrics,
    servings, total_min, kcal, protein, fat, carbs
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18);

-- name: FoodUpdateImportedRecipe :exec
-- A changed source record: every imported field is replaced, the annotation of
-- the steps is dropped (the steps may have changed). Fields later stages own
-- (dish type, cuisine, allergens, rating, duplicates) are left alone.
UPDATE food_recipes SET
    source_url = sqlc.arg(source_url), source_lastmod = sqlc.arg(source_lastmod),
    content_hash = sqlc.arg(content_hash), imported_at = now(),
    views = sqlc.arg(views), likes = sqlc.arg(likes),
    title = sqlc.arg(title), description = sqlc.arg(description),
    course = sqlc.arg(course), source_rubrics = sqlc.arg(source_rubrics),
    servings = sqlc.arg(servings), total_min = sqlc.arg(total_min),
    kcal = sqlc.arg(kcal), protein = sqlc.arg(protein), fat = sqlc.arg(fat), carbs = sqlc.arg(carbs),
    nutrition_computed = false,
    steps_annotated_at = NULL
WHERE id = sqlc.arg(id);

-- name: FoodDeleteRecipeIngredients :exec
DELETE FROM food_recipe_ingredients WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodDeleteRecipeSteps :exec
DELETE FROM food_recipe_steps WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodCopyRecipeIngredients :copyfrom
INSERT INTO food_recipe_ingredients (recipe_id, pos, raw) VALUES ($1, $2, $3);

-- name: FoodCopyRecipeSteps :copyfrom
INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1, $2, $3);

-- name: FoodOpenImportRun :one
-- The newest unfinished run of a source: an interrupted import to continue.
SELECT source, started_at, cursor, stats, finished_at
FROM food_import_runs
WHERE source = $1 AND finished_at IS NULL
ORDER BY started_at DESC
LIMIT 1;

-- name: FoodStartImportRun :one
INSERT INTO food_import_runs (source, cursor, stats)
VALUES ($1, $2, $3)
RETURNING started_at;

-- name: FoodSaveImportRun :exec
UPDATE food_import_runs SET cursor = $3, stats = $4
WHERE source = $1 AND started_at = $2;

-- name: FoodFinishImportRun :exec
UPDATE food_import_runs SET cursor = $3, stats = $4, finished_at = now()
WHERE source = $1 AND started_at = $2;

-- name: FoodLatestImportRuns :many
-- The latest run of every source that has one.
SELECT DISTINCT ON (source) source, started_at, cursor, stats, finished_at
FROM food_import_runs
ORDER BY source, started_at DESC;

-- name: FoodRecipeCountsBySource :many
SELECT source, count(*)::bigint AS total, count(hidden_at)::bigint AS hidden
FROM food_recipes
WHERE workspace_id IS NULL
GROUP BY source
ORDER BY source;

-- name: FoodIngredientDictionary :many
-- The approved reference ingredients the ingredient stage matches against,
-- in id order (the order breaks similarity ties).
SELECT id, name, synonyms, piece_grams, ml_grams, unit_grams
FROM food_ingredients
WHERE status = 'approved'
ORDER BY id;

-- name: FoodResolvedUnmatched :many
-- Lines an owner or the resolver already mapped to a reference ingredient:
-- they match exactly from then on.
SELECT u.raw_norm, u.resolved_ingredient_id::uuid AS ingredient_id
FROM food_ingredient_unmatched u
JOIN food_ingredients i ON i.id = u.resolved_ingredient_id
WHERE i.status = 'approved';

-- name: FoodCatalogueRecipeIDsAfter :many
-- One page of catalogue recipe ids in id order, after the given id.
SELECT id FROM food_recipes
WHERE workspace_id IS NULL AND id > sqlc.arg(after)::uuid
ORDER BY id
LIMIT sqlc.arg(page_size)::int;

-- name: FoodRecipeIngredientLines :many
SELECT recipe_id, pos, raw FROM food_recipe_ingredients
WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodApplyIngredientMatches :exec
-- Writes the result of the ingredient stage for many lines at once: lines is a
-- JSON array of {recipe_id, pos, ingredient_id, qty, qty_max, unit, grams,
-- optional} (null where unknown). Lines that already hold the same values are
-- left untouched.
UPDATE food_recipe_ingredients t SET
    ingredient_id = u.ingredient_id,
    qty = u.qty,
    qty_max = u.qty_max,
    unit = u.unit,
    grams = u.grams,
    optional = u.optional
FROM jsonb_to_recordset(sqlc.arg(lines)::jsonb) AS u(
    recipe_id uuid, pos integer, ingredient_id uuid, qty double precision,
    qty_max double precision, unit text, grams double precision, optional boolean
)
WHERE t.recipe_id = u.recipe_id AND t.pos = u.pos
  AND (t.ingredient_id IS DISTINCT FROM u.ingredient_id
       OR t.qty IS DISTINCT FROM u.qty
       OR t.qty_max IS DISTINCT FROM u.qty_max
       OR t.unit IS DISTINCT FROM u.unit
       OR t.grams IS DISTINCT FROM u.grams
       OR t.optional IS DISTINCT FROM u.optional);

-- name: FoodAddUnmatched :exec
-- Counts lines the matcher did not know (an import adds to the counts).
INSERT INTO food_ingredient_unmatched (raw_norm, example_raw, seen_count)
SELECT raw_norm, example_raw, seen_count
FROM jsonb_to_recordset(sqlc.arg(lines)::jsonb) AS u(raw_norm text, example_raw text, seen_count integer)
ON CONFLICT (raw_norm) DO UPDATE
SET seen_count = food_ingredient_unmatched.seen_count + excluded.seen_count;

-- name: FoodSetUnmatched :exec
-- Counts lines the matcher did not know (a recompute states the totals).
INSERT INTO food_ingredient_unmatched (raw_norm, example_raw, seen_count)
SELECT raw_norm, example_raw, seen_count
FROM jsonb_to_recordset(sqlc.arg(lines)::jsonb) AS u(raw_norm text, example_raw text, seen_count integer)
ON CONFLICT (raw_norm) DO UPDATE SET seen_count = excluded.seen_count;

-- name: FoodPruneUnmatched :exec
-- After a recompute: the names that no line has any more. Resolved ones stay
-- (with zero lines), the rest go.
WITH gone AS (
    SELECT raw_norm FROM food_ingredient_unmatched WHERE raw_norm <> ALL(sqlc.arg(seen)::text[])
), del AS (
    DELETE FROM food_ingredient_unmatched
    WHERE raw_norm IN (SELECT raw_norm FROM gone) AND resolved_ingredient_id IS NULL
)
UPDATE food_ingredient_unmatched SET seen_count = 0
WHERE raw_norm IN (SELECT raw_norm FROM gone) AND resolved_ingredient_id IS NOT NULL;

-- name: FoodIngredientMatchTotals :one
-- The ingredient stage report: lines and recipes of the catalogue by outcome.
SELECT
    count(*)::bigint AS lines,
    count(*) FILTER (WHERE ri.ingredient_id IS NOT NULL)::bigint AS matched,
    count(*) FILTER (WHERE ri.qty IS NOT NULL)::bigint AS with_qty,
    count(*) FILTER (WHERE ri.ingredient_id IS NOT NULL AND ri.qty IS NOT NULL)::bigint AS matched_with_qty,
    count(*) FILTER (WHERE ri.ingredient_id IS NOT NULL AND ri.qty IS NOT NULL AND ri.grams IS NOT NULL)::bigint AS matched_with_grams
FROM food_recipe_ingredients ri
JOIN food_recipes r ON r.id = ri.recipe_id
WHERE r.workspace_id IS NULL;

-- name: FoodAllMatchedRecipeCount :one
SELECT count(*)::bigint AS total,
       count(*) FILTER (WHERE all_matched)::bigint AS fully_matched
FROM (
    SELECT bool_and(ri.ingredient_id IS NOT NULL) AS all_matched
    FROM food_recipe_ingredients ri
    JOIN food_recipes r ON r.id = ri.recipe_id
    WHERE r.workspace_id IS NULL
    GROUP BY ri.recipe_id
) s;

-- name: FoodTopUnmatched :many
-- The unknown ingredient names that occur most, for the status report.
SELECT raw_norm, example_raw, seen_count FROM food_ingredient_unmatched
WHERE resolved_ingredient_id IS NULL AND seen_count > 0
ORDER BY seen_count DESC, raw_norm
LIMIT sqlc.arg(max_rows)::int;

-- name: FoodDraftIngredients :many
-- Ingredients waiting for the owner's approval.
SELECT id, name, synonyms FROM food_ingredients
WHERE status = 'draft'
ORDER BY name;

-- name: FoodApproveIngredient :one
-- Approves a draft; an unknown id or an approved ingredient gives no row.
UPDATE food_ingredients SET status = 'approved'
WHERE id = $1 AND status = 'draft'
RETURNING name;

-- name: FoodRecipeAllergenLines :many
-- The lines of the given recipes as the allergen stage reads them: the raw
-- text and the allergens of the matched reference ingredient. A line counts
-- as known only when its ingredient is approved.
SELECT ri.recipe_id, ri.raw,
       coalesce(i.status = 'approved', false)::boolean AS known,
       coalesce(i.allergens, '{}')::text[] AS allergens
FROM food_recipe_ingredients ri
LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id
WHERE ri.recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodApplyAllergens :exec
-- Writes the result of the allergen stage for many recipes at once: results
-- is a JSON array of {recipe_id, allergens, all_matched}. Recipes that already
-- hold the same values are left untouched.
UPDATE food_recipes r SET
    allergens = u.allergens,
    all_matched = u.all_matched
FROM jsonb_to_recordset(sqlc.arg(results)::jsonb) AS u(recipe_id uuid, allergens text[], all_matched boolean)
WHERE r.id = u.recipe_id
  AND (r.allergens IS DISTINCT FROM u.allergens OR r.all_matched IS DISTINCT FROM u.all_matched);

-- name: FoodAllergenTotals :many
-- The allergen stage report: catalogue recipes per allergen, plus the totals.
SELECT 'total'::text AS allergen, count(*)::bigint AS recipes
FROM food_recipes WHERE workspace_id IS NULL
UNION ALL
SELECT 'unknown', count(*) FROM food_recipes WHERE workspace_id IS NULL AND NOT all_matched
UNION ALL
SELECT a, count(*) FROM food_recipes r, unnest(r.allergens) AS a
WHERE r.workspace_id IS NULL GROUP BY a;
