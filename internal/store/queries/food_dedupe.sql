-- name: FoodApplyRatingInputs :exec
-- The povarenok vote model (DESIGN §3, constants in importer/rating.go): the
-- site has no stars, so r comes from likes per 1000 views and n from the
-- likes. A recipe without views or without a likes count has no rating of
-- its own (NULL, 0 votes). Other sources keep what their dataset gave. ids is
-- NULL for the whole catalogue.
UPDATE food_recipes r
SET rating_value = x.value, rating_count = x.votes
FROM (
    SELECT id,
           CASE WHEN views > 0 AND likes IS NOT NULL
                THEN sqlc.arg(base)::float8 + sqlc.arg(span)::float8 * least(1.0, (likes::float8 * 1000 / views) / sqlc.arg(cap_lp)::float8)
           END AS value,
           CASE WHEN views > 0 AND likes IS NOT NULL
                THEN floor(likes::float8 / sqlc.arg(likes_per_vote)::float8)::int
                ELSE 0
           END AS votes
    FROM food_recipes
    WHERE workspace_id IS NULL AND source = 'povarenok'
      AND (sqlc.narg(ids)::uuid[] IS NULL OR id = ANY(sqlc.narg(ids)::uuid[]))
) x
WHERE r.id = x.id
  AND (r.rating_value IS DISTINCT FROM x.value OR r.rating_count IS DISTINCT FROM x.votes);

-- name: FoodApplyRatingBayes :exec
-- rating_bayes = (C*m + n*r) / (C + n); m is the mean rating of the recipes of
-- the source that have votes (the default when the source has none), a recipe
-- without a rating of its own gets m.
WITH means AS (
    SELECT source,
           coalesce(avg(rating_value) FILTER (WHERE rating_count > 0), sqlc.arg(default_mean)::float8) AS mean
    FROM food_recipes
    WHERE workspace_id IS NULL
    GROUP BY source
)
UPDATE food_recipes r
SET rating_bayes = (sqlc.arg(prior)::float8 * m.mean + r.rating_count * coalesce(r.rating_value, m.mean))
                   / (sqlc.arg(prior)::float8 + r.rating_count)
FROM means m
WHERE m.source = r.source AND r.workspace_id IS NULL
  AND (sqlc.narg(ids)::uuid[] IS NULL OR r.id = ANY(sqlc.narg(ids)::uuid[]))
  AND r.rating_bayes IS DISTINCT FROM
      (sqlc.arg(prior)::float8 * m.mean + r.rating_count * coalesce(r.rating_value, m.mean))
      / (sqlc.arg(prior)::float8 + r.rating_count);

-- name: FoodComputeDedupeKeys :many
-- Sets dedupe_key (DESIGN §3): the sorted lexemes of the title without the
-- noise words, then a hash of the sorted ids of the non-staple, non-optional
-- ingredients. A recipe whose title has no lexemes, that matches no such
-- ingredient, or where more than a third of them are unmatched, gets NULL and
-- stays a card of its own. A recipe whose key changed leaves its group (its
-- canonical_id is cleared). Returns the old keys of the recipes that changed,
-- so the groups they left can be elected again. ids is NULL for the whole
-- catalogue.
WITH scope AS (
    SELECT id, dedupe_key AS old_key, title
    FROM food_recipes
    WHERE workspace_id IS NULL
      AND (sqlc.narg(ids)::uuid[] IS NULL OR id = ANY(sqlc.narg(ids)::uuid[]))
), lex AS (
    SELECT s.id, string_agg(l.lexeme, ' ' ORDER BY l.lexeme) AS title_key
    FROM scope s
    CROSS JOIN LATERAL unnest(to_tsvector('russian', craft_search_text(s.title))) l
    WHERE l.lexeme <> ALL (SELECT lexeme FROM unnest(to_tsvector('russian', 'рецепт классический домашний')))
    GROUP BY s.id
), ing AS (
    SELECT s.id,
           count(*) FILTER (WHERE NOT ri.optional AND (ri.ingredient_id IS NULL OR NOT i.staple)) AS total,
           count(*) FILTER (WHERE NOT ri.optional AND ri.ingredient_id IS NULL) AS unmatched,
           array_agg(DISTINCT ri.ingredient_id ORDER BY ri.ingredient_id)
               FILTER (WHERE NOT ri.optional AND ri.ingredient_id IS NOT NULL AND NOT i.staple) AS main_ids
    FROM scope s
    JOIN food_recipe_ingredients ri ON ri.recipe_id = s.id
    LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id
    GROUP BY s.id
), keyed AS (
    SELECT s.id, s.old_key,
           CASE WHEN l.title_key IS NOT NULL AND g.main_ids IS NOT NULL AND g.unmatched * 3 <= g.total
                THEN l.title_key || ':' || md5(array_to_string(g.main_ids, ','))
           END AS new_key
    FROM scope s
    LEFT JOIN lex l ON l.id = s.id
    LEFT JOIN ing g ON g.id = s.id
)
UPDATE food_recipes r
SET dedupe_key = k.new_key,
    canonical_id = NULL
FROM keyed k
WHERE r.id = k.id AND r.dedupe_key IS DISTINCT FROM k.new_key
RETURNING coalesce(k.old_key, '')::text AS old_key;

-- name: FoodElectCanonical :execrows
-- Chooses the main version of every duplicate group among the visible
-- catalogue recipes (not hidden, source enabled) and points the others at it
-- (DESIGN §3): all_matched first, so a safe version is not hidden behind an
-- unknown one, then rating_bayes, then views (more views mean more interest),
-- then the number of filled fields, then id.
-- A recipe that is hidden, has no key or sits alone has canonical_id NULL.
-- every = true elects all groups; otherwise only the groups of the keys of
-- the recipes in ids plus extra_keys.
WITH wanted AS (
    SELECT dedupe_key AS k FROM food_recipes
    WHERE NOT sqlc.arg(every)::bool AND id = ANY(sqlc.narg(ids)::uuid[]) AND dedupe_key IS NOT NULL
    UNION
    SELECT unnest(sqlc.arg(extra_keys)::text[])
), cand AS (
    SELECT r.id, r.dedupe_key,
           row_number() OVER (
               PARTITION BY r.dedupe_key
               ORDER BY r.all_matched DESC, r.rating_bayes DESC, r.views DESC,
                        ((r.description <> '')::int + (r.image_url IS NOT NULL)::int + (r.total_min IS NOT NULL)::int
                         + (r.kcal IS NOT NULL)::int + (r.cuisine IS NOT NULL)::int + (r.source_url IS NOT NULL)::int) DESC,
                        r.id
           ) AS rn
    FROM food_recipes r
    JOIN food_sources s ON s.code = r.source
    WHERE r.workspace_id IS NULL AND r.hidden_at IS NULL AND s.enabled AND r.dedupe_key IS NOT NULL
      AND (sqlc.arg(every)::bool OR r.dedupe_key IN (SELECT k FROM wanted))
), main AS (
    SELECT dedupe_key, id FROM cand WHERE rn = 1
), target AS (
    SELECT r.id,
           CASE WHEN c.id IS NULL OR c.rn = 1 THEN NULL ELSE m.id END AS canonical
    FROM food_recipes r
    LEFT JOIN cand c ON c.id = r.id
    LEFT JOIN main m ON m.dedupe_key = c.dedupe_key
    WHERE r.workspace_id IS NULL
      AND (sqlc.arg(every)::bool OR r.dedupe_key IN (SELECT k FROM wanted))
)
UPDATE food_recipes r
SET canonical_id = t.canonical
FROM target t
WHERE r.id = t.id AND r.canonical_id IS DISTINCT FROM t.canonical;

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
