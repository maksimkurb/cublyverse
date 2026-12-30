-- name: FoodExistingRecipes :many
-- The catalogue recipes of one source among the given source ids, with the
-- hash the importer compares against.
SELECT id, source_id, content_hash
FROM food_recipes
WHERE source = sqlc.arg(source)::text
  AND workspace_id IS NULL
  AND source_id = ANY(sqlc.arg(source_ids)::text[]);

-- name: FoodDeleteRecipeIngredients :exec
DELETE FROM food_recipe_ingredients WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodDeleteRecipeSteps :exec
DELETE FROM food_recipe_steps WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodCopyRecipeSteps :copyfrom
INSERT INTO food_recipe_steps (recipe_id, pos, text, image_url) VALUES ($1, $2, $3, $4);

-- name: FoodCopyRecipeStepsWithMarkup :copyfrom
-- Import-only step insert carrying the markup columns, so a rewritten
-- recipe keeps the annotation of steps whose text did not change (markup
-- persistence across reimports, DESIGN §3). Fresh and non-carried steps
-- pass NULL / '[]' / '[]', exactly the column defaults the plain copy
-- above relies on for own recipes.
INSERT INTO food_recipe_steps (recipe_id, pos, text, text_annotated, refs, timers, image_url) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: FoodImportRecipeStamps :many
-- The steps_annotated_at stamps of the changed recipes of one import
-- batch, loaded before their rows are rewritten so the update can keep
-- the stamp of a recipe whose step markup all carries over.
SELECT id, steps_annotated_at FROM food_recipes
WHERE id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodImportStepMarkupRows :many
-- The stored steps of the changed recipes of one import batch, with
-- their markup, loaded before the steps are deleted and rewritten. The
-- importer carries text_annotated/refs/timers over to a rewritten step
-- whose position and text are unchanged.
SELECT recipe_id, pos, text, text_annotated, refs, timers
FROM food_recipe_steps
WHERE recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[])
ORDER BY recipe_id, pos;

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

-- name: FoodSetUnmatched :exec
-- Counts lines the matcher did not know (an import states the totals).
INSERT INTO food_ingredient_unmatched (raw_norm, example_raw, seen_count)
SELECT raw_norm, example_raw, seen_count
FROM jsonb_to_recordset(sqlc.arg(lines)::jsonb) AS u(raw_norm text, example_raw text, seen_count integer)
ON CONFLICT (raw_norm) DO UPDATE SET seen_count = excluded.seen_count;

-- name: FoodAddUnmatched :exec
-- Counts lines the matcher did not know (a space recipe adds to the counts).
INSERT INTO food_ingredient_unmatched (raw_norm, example_raw, seen_count)
SELECT raw_norm, example_raw, seen_count
FROM jsonb_to_recordset(sqlc.arg(lines)::jsonb) AS u(raw_norm text, example_raw text, seen_count integer)
ON CONFLICT (raw_norm) DO UPDATE
SET seen_count = food_ingredient_unmatched.seen_count + excluded.seen_count;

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

-- name: FoodAllergenTotals :many
-- The allergen stage report: catalogue recipes per allergen, plus the totals.
SELECT 'total'::text AS allergen, count(*)::bigint AS recipes
FROM food_recipes WHERE workspace_id IS NULL
UNION ALL
SELECT 'unknown', count(*) FROM food_recipes WHERE workspace_id IS NULL AND NOT all_matched
UNION ALL
SELECT a, count(*) FROM food_recipes r, unnest(r.allergens) AS a
WHERE r.workspace_id IS NULL GROUP BY a;

-- name: FoodIngredientCatalog :many
-- The approved reference ingredients with everything the in-memory
-- normalization needs: the matcher input plus the per-100-g nutrition, the
-- staple and protein flags and the allergens. One query loads the whole
-- reference set before an import; the import itself never reads back what it
-- wrote. In id order, which breaks similarity ties.
SELECT id, name, synonyms, piece_grams, ml_grams, unit_grams,
       staple, protein_kind, kcal, protein, fat, carbs, fiber, allergens
FROM food_ingredients
WHERE status = 'approved'
ORDER BY id;

-- name: FoodTitleKeys :many
-- The sorted title lexemes of the dedupe key (DESIGN §3) for free-text
-- titles, computed read-only by PostgreSQL: the same expression the old
-- dedupe stage used, without touching any stored recipe. Empty when the title
-- has no lexemes outside the noise words.
SELECT t.title::text AS title,
       coalesce((SELECT string_agg(l.lexeme, ' ' ORDER BY l.lexeme)
        FROM unnest(to_tsvector('russian', craft_search_text(t.title))) l
        WHERE l.lexeme <> ALL (SELECT lexeme FROM unnest(to_tsvector('russian', 'рецепт классический домашний')))), '')::text AS title_key
FROM unnest(sqlc.arg(titles)::text[]) AS t(title);

-- name: FoodCopyFullRecipes :copyfrom
-- Inserts catalogue recipes with every column the import computes in memory:
-- the source fields, the normalized features, nutrition, allergens, rating
-- and duplicates. A re-run updates changed rows with FoodUpdateFullRecipe.
INSERT INTO food_recipes (
    id, source, source_id, source_url, source_lastmod, content_hash,
    views, likes, title, description, course, source_rubrics, servings, total_min, image_url, extra_image_urls,
    kcal, protein, fat, carbs, fiber, fiber_partial, labels, nutrition_computed,
    dish_type, cuisine, protein_kind, allergens, all_matched,
    rating_value, rating_count, rating_bayes, dedupe_key, canonical_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34);

-- name: FoodUpdateFullRecipe :exec
-- Replaces every imported and computed column of a catalogue recipe whose
-- content hash changed. steps_annotated_at is kept only when
-- keep_annotated is set — the importer sets it iff the recipe was stamped
-- and every new text step carries its markup over unchanged (DESIGN §3,
-- markup persistence); otherwise the stamp is cleared and the recipe is
-- marked up again on the next trigger.
UPDATE food_recipes SET
    source_url = sqlc.arg(source_url), source_lastmod = sqlc.arg(source_lastmod),
    content_hash = sqlc.arg(content_hash), imported_at = now(),
    views = sqlc.arg(views), likes = sqlc.arg(likes),
    title = sqlc.arg(title), description = sqlc.arg(description),
    course = sqlc.arg(course), source_rubrics = sqlc.arg(source_rubrics),
    servings = sqlc.arg(servings), total_min = sqlc.arg(total_min),
    image_url = sqlc.arg(image_url), extra_image_urls = sqlc.arg(extra_image_urls),
    kcal = sqlc.arg(kcal), protein = sqlc.arg(protein), fat = sqlc.arg(fat), carbs = sqlc.arg(carbs),
    fiber = sqlc.arg(fiber), fiber_partial = sqlc.arg(fiber_partial),
    labels = sqlc.arg(labels), nutrition_computed = sqlc.arg(nutrition_computed),
    dish_type = sqlc.arg(dish_type), cuisine = sqlc.arg(cuisine), protein_kind = sqlc.arg(protein_kind),
    allergens = sqlc.arg(allergens), all_matched = sqlc.arg(all_matched),
    rating_value = sqlc.arg(rating_value), rating_count = sqlc.arg(rating_count), rating_bayes = sqlc.arg(rating_bayes),
    dedupe_key = sqlc.arg(dedupe_key), canonical_id = sqlc.arg(canonical_id),
    steps_annotated_at = CASE WHEN sqlc.arg(keep_annotated)::bool THEN steps_annotated_at ELSE NULL END
WHERE id = sqlc.arg(id);

-- name: FoodCopyFullLines :copyfrom
-- Inserts the ingredient lines of normalized recipes with the match the
-- in-memory normalization computed (ingredient, quantity, grams, main flag).
INSERT INTO food_recipe_ingredients
    (recipe_id, pos, raw, ingredient_id, qty, qty_max, unit, grams, optional, is_main)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: FoodElectionRows :many
-- The minimal catalogue rows the in-memory duplicate election merges with the
-- normalized import set: the key, the election inputs and the current main
-- version. Recipes of other sources keep their groups without a re-read.
SELECT r.id, r.source, r.source_id, r.dedupe_key, r.canonical_id,
       r.all_matched, r.rating_bayes, r.views,
       r.description, r.image_url, r.total_min, r.kcal, r.cuisine, r.source_url,
       (r.hidden_at IS NOT NULL)::boolean AS hidden, s.enabled AS source_enabled
FROM food_recipes r
JOIN food_sources s ON s.code = r.source
WHERE r.workspace_id IS NULL;

-- name: FoodApplyCanonical :exec
-- Points recipes at the main versions the in-memory election chose. ids and
-- canonicals pair up by position; a NULL canonical makes the recipe a main
-- version of its own.
UPDATE food_recipes r SET canonical_id = u.canonical
FROM (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(canonicals)::uuid[]) AS canonical) u
WHERE r.id = u.id AND r.canonical_id IS DISTINCT FROM u.canonical;

-- name: FoodSourceEnabled :one
-- Whether the source takes part in the duplicate election.
SELECT enabled FROM food_sources WHERE code = $1;

-- name: FoodRecomputeIngredientRecipeCounts :execrows
-- Restores food_ingredients.recipe_count, the number of distinct visible main
-- catalogue recipes per ingredient; only rows whose value changed are written.
UPDATE food_ingredients i SET recipe_count = c.n
FROM (
    SELECT ing.id, coalesce(used.n, 0)::integer AS n
    FROM food_ingredients ing
    LEFT JOIN (
        SELECT ri.ingredient_id, count(DISTINCT ri.recipe_id) AS n
        FROM food_recipe_ingredients ri
        JOIN food_recipes r ON r.id = ri.recipe_id
        WHERE r.workspace_id IS NULL AND r.canonical_id IS NULL AND r.hidden_at IS NULL
          AND ri.ingredient_id IS NOT NULL
        GROUP BY ri.ingredient_id
    ) used ON used.ingredient_id = ing.id
) c
WHERE i.id = c.id AND i.recipe_count <> c.n;
