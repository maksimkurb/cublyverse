-- name: FoodSetSourceEnabled :execrows
UPDATE food_sources SET enabled = sqlc.arg(enabled) WHERE code = sqlc.arg(code);

-- name: FoodHideSourceRecipes :execrows
UPDATE food_recipes SET hidden_at = now()
WHERE workspace_id IS NULL AND source = $1 AND hidden_at IS NULL;

-- name: FoodShowSourceRecipes :execrows
UPDATE food_recipes SET hidden_at = NULL
WHERE workspace_id IS NULL AND source = $1 AND hidden_at IS NOT NULL;

-- name: FoodRecipeAvailability :one
-- Whether a catalogue recipe is hidden and whether its source is switched off.
SELECT (r.hidden_at IS NOT NULL)::bool AS hidden, s.enabled AS source_enabled
FROM food_recipes r
JOIN food_sources s ON s.code = r.source
WHERE r.id = $1;

-- name: FoodQualityRecipeCount :one
-- The acceptance report of F2-9: recipes and fully matched recipes among the
-- 10 thousand best main versions of the visible catalogue (a main version has
-- no canonical_id; hidden recipes are out; the best go first by rating).
SELECT count(*)::bigint AS total,
       count(*) FILTER (WHERE top.all_matched)::bigint AS fully_matched
FROM (
    SELECT all_matched FROM food_recipes
    WHERE workspace_id IS NULL AND canonical_id IS NULL AND hidden_at IS NULL
    ORDER BY rating_bayes DESC NULLS LAST, id
    LIMIT 10000
) top;

-- name: FoodQualityLineTotals :one
-- The ingredient lines of the same 10 thousand best main versions: how many
-- are matched and how many of the matched lines with a quantity got grams.
SELECT count(*)::bigint AS lines,
       count(*) FILTER (WHERE ri.ingredient_id IS NOT NULL)::bigint AS matched,
       count(*) FILTER (WHERE ri.qty IS NOT NULL)::bigint AS with_qty,
       count(*) FILTER (WHERE ri.ingredient_id IS NOT NULL AND ri.qty IS NOT NULL)::bigint AS matched_with_qty,
       count(*) FILTER (WHERE ri.ingredient_id IS NOT NULL AND ri.qty IS NOT NULL AND ri.grams IS NOT NULL)::bigint AS matched_with_grams
FROM food_recipe_ingredients ri
JOIN (
    SELECT id FROM food_recipes
    WHERE workspace_id IS NULL AND canonical_id IS NULL AND hidden_at IS NULL
    ORDER BY rating_bayes DESC NULLS LAST, id
    LIMIT 10000
) top ON top.id = ri.recipe_id;

-- name: FoodDedupeTotals :one
-- Duplicate groups among the visible catalogue: how many have two or more
-- recipes and how many recipes sit in them.
SELECT count(*)::bigint AS groups, coalesce(sum(size), 0)::bigint AS recipes
FROM (
    SELECT count(*) AS size
    FROM food_recipes r
    JOIN food_sources s ON s.code = r.source
    WHERE r.workspace_id IS NULL AND r.hidden_at IS NULL AND s.enabled AND r.dedupe_key IS NOT NULL
    GROUP BY r.dedupe_key
    HAVING count(*) > 1
) g;
