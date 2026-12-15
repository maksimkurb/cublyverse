-- Candidate pool of the week planner (docs/food/DESIGN.md §4, story F5-2):
-- the best main versions and the recipes of the space with the hard filters
-- already applied (equipment of the space, allergens, never-eat products,
-- never-suggest groups). Scoring, the repeat window and the time limit live
-- in the pure package suggest; this file only cuts the pool.

-- name: ListSuggestCandidates :many
-- The best pool_limit main versions and space recipes of the given dish types,
-- best rating first. Every filter is a no-op when its "any" value is passed:
-- an empty dish_types list, has_allergy false, empty never_ids, a NULL
-- max_min and sandwich_only false. The caller asks once per meal and merges
-- the pools. For breakfast the caller passes max_min = breakfast_max_min
-- and sandwich_only true, so the best pool_limit rows are taken AFTER the
-- breakfast time limit and the sandwich narrowing (a snack recipe counts
-- as a sandwich when a «Бутерброды» rubric or a sandwich word in the title
-- says so, mirroring suggest.IsSandwich) instead of being crowded out by
-- long or non-sandwich rows; favourite recipes keep passing with unknown
-- or over-limit time (known-liked ones arrive via ListSuggestKnownPool).
-- The catalogue branch reads the partial rating index in order and stops
-- at the limit; the space branch is tiny, so the outer sort costs nothing
-- (a single scan over the OR of both would sort the whole catalogue
-- instead).
SELECT t.id, t.title, t.dish_type, t.protein_kind, t.cuisine, t.course, t.source_rubrics, t.total_min,
       t.rating_bayes, t.views, t.labels, t.fat, t.fiber, t.protein, t.kcal, t.servings,
       t.group_id, t.is_space, t.dedupe_key
FROM (
    SELECT r.id, r.title, r.dish_type, r.protein_kind, r.cuisine, r.course, r.source_rubrics, r.total_min,
           r.rating_bayes, r.views, r.labels, r.fat, r.fiber, r.protein, r.kcal, r.servings,
           coalesce(r.canonical_id, r.id) AS group_id,
           false AS is_space,
           r.dedupe_key
    FROM food_recipes r
    WHERE r.workspace_id IS NULL
      AND r.canonical_id IS NULL
      AND r.hidden_at IS NULL
      AND (coalesce(array_length(sqlc.arg(dish_types)::text[], 1), 0) = 0
           OR r.dish_type = ANY(sqlc.arg(dish_types)::text[]))
      AND (NOT sqlc.arg(sandwich_only)::bool
           OR r.dish_type <> 'snack'
           OR EXISTS (SELECT 1 FROM unnest(coalesce(r.source_rubrics, '{}'::text[])) AS rb
                      WHERE lower(rb) LIKE '%бутерброд%')
           OR lower(r.title) ~ '(бутерброд|сэндвич|сендвич|сандвич|брускетт|канапе)')
      AND (sqlc.narg(max_min)::int IS NULL
           OR (r.total_min IS NOT NULL AND r.total_min <= sqlc.narg(max_min)::int)
           OR EXISTS (SELECT 1 FROM food_favorites fav
                      WHERE fav.workspace_id = sqlc.arg(workspace_id)::uuid
                        AND fav.recipe_id = r.id))
      AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
      AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
           OR NOT EXISTS (
               SELECT 1
               FROM food_recipe_ingredients ri
               WHERE ri.recipe_id = r.id
                 AND ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_equipment e
          WHERE e.recipe_id = r.id
            AND NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_feedback f
          JOIN food_recipes r2 ON r2.id = f.recipe_id
          JOIN workspace_members m ON m.workspace_id = f.workspace_id AND m.user_id = f.user_id
          WHERE f.workspace_id = sqlc.arg(workspace_id)::uuid
            AND f.never_suggest
            AND coalesce(r2.canonical_id, r2.id) = r.id)
    ORDER BY r.rating_bayes DESC, r.views DESC NULLS LAST, r.id
    LIMIT sqlc.arg(pool_limit)::int
) t
UNION ALL
SELECT t.id, t.title, t.dish_type, t.protein_kind, t.cuisine, t.course, t.source_rubrics, t.total_min,
       t.rating_bayes, t.views, t.labels, t.fat, t.fiber, t.protein, t.kcal, t.servings,
       t.group_id, t.is_space, t.dedupe_key
FROM (
    SELECT r.id, r.title, r.dish_type, r.protein_kind, r.cuisine, r.course, r.source_rubrics, r.total_min,
           r.rating_bayes, r.views, r.labels, r.fat, r.fiber, r.protein, r.kcal, r.servings,
           coalesce(r.canonical_id, r.id) AS group_id,
           true AS is_space,
           r.dedupe_key
    FROM food_recipes r
    WHERE r.workspace_id = sqlc.arg(workspace_id)::uuid
      AND r.canonical_id IS NULL
      AND r.hidden_at IS NULL
      AND (coalesce(array_length(sqlc.arg(dish_types)::text[], 1), 0) = 0
           OR r.dish_type = ANY(sqlc.arg(dish_types)::text[]))
      AND (NOT sqlc.arg(sandwich_only)::bool
           OR r.dish_type <> 'snack'
           OR EXISTS (SELECT 1 FROM unnest(coalesce(r.source_rubrics, '{}'::text[])) AS rb
                      WHERE lower(rb) LIKE '%бутерброд%')
           OR lower(r.title) ~ '(бутерброд|сэндвич|сендвич|сандвич|брускетт|канапе)')
      AND (sqlc.narg(max_min)::int IS NULL
           OR (r.total_min IS NOT NULL AND r.total_min <= sqlc.narg(max_min)::int)
           OR EXISTS (SELECT 1 FROM food_favorites fav
                      WHERE fav.workspace_id = sqlc.arg(workspace_id)::uuid
                        AND fav.recipe_id = r.id))
      AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
      AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
           OR NOT EXISTS (
               SELECT 1
               FROM food_recipe_ingredients ri
               WHERE ri.recipe_id = r.id
                 AND ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_equipment e
          WHERE e.recipe_id = r.id
            AND NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_feedback f
          JOIN food_recipes r2 ON r2.id = f.recipe_id
          JOIN workspace_members m ON m.workspace_id = f.workspace_id AND m.user_id = f.user_id
          WHERE f.workspace_id = sqlc.arg(workspace_id)::uuid
            AND f.never_suggest
            AND coalesce(r2.canonical_id, r2.id) = r.id)
) t
ORDER BY rating_bayes DESC, views DESC NULLS LAST, id
LIMIT sqlc.arg(pool_limit)::int;

-- name: ListSuggestKnownPool :many
-- The best known_limit recipes under the same hard filters, without the dish
-- filter: the service matches them against food_known_dishes in Go, so liked
-- dishes below the per-meal cut still reach the pool (DESIGN §4). Same shape
-- as ListSuggestCandidates: an index-ordered catalogue branch and a tiny
-- space branch.
SELECT t.id, t.title, t.dish_type, t.protein_kind, t.cuisine, t.course, t.source_rubrics, t.total_min,
       t.rating_bayes, t.views, t.labels, t.fat, t.fiber, t.protein, t.kcal, t.servings,
       t.group_id, t.is_space, t.dedupe_key
FROM (
    SELECT r.id, r.title, r.dish_type, r.protein_kind, r.cuisine, r.course, r.source_rubrics, r.total_min,
           r.rating_bayes, r.views, r.labels, r.fat, r.fiber, r.protein, r.kcal, r.servings,
           coalesce(r.canonical_id, r.id) AS group_id,
           false AS is_space,
           r.dedupe_key
    FROM food_recipes r
    WHERE r.workspace_id IS NULL
      AND r.canonical_id IS NULL
      AND r.hidden_at IS NULL
      AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
      AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
           OR NOT EXISTS (
               SELECT 1
               FROM food_recipe_ingredients ri
               WHERE ri.recipe_id = r.id
                 AND ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_equipment e
          WHERE e.recipe_id = r.id
            AND NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_feedback f
          JOIN food_recipes r2 ON r2.id = f.recipe_id
          JOIN workspace_members m ON m.workspace_id = f.workspace_id AND m.user_id = f.user_id
          WHERE f.workspace_id = sqlc.arg(workspace_id)::uuid
            AND f.never_suggest
            AND coalesce(r2.canonical_id, r2.id) = r.id)
    ORDER BY r.rating_bayes DESC, r.views DESC NULLS LAST, r.id
    LIMIT sqlc.arg(known_limit)::int
) t
UNION ALL
SELECT t.id, t.title, t.dish_type, t.protein_kind, t.cuisine, t.course, t.source_rubrics, t.total_min,
       t.rating_bayes, t.views, t.labels, t.fat, t.fiber, t.protein, t.kcal, t.servings,
       t.group_id, t.is_space, t.dedupe_key
FROM (
    SELECT r.id, r.title, r.dish_type, r.protein_kind, r.cuisine, r.course, r.source_rubrics, r.total_min,
           r.rating_bayes, r.views, r.labels, r.fat, r.fiber, r.protein, r.kcal, r.servings,
           coalesce(r.canonical_id, r.id) AS group_id,
           true AS is_space,
           r.dedupe_key
    FROM food_recipes r
    WHERE r.workspace_id = sqlc.arg(workspace_id)::uuid
      AND r.canonical_id IS NULL
      AND r.hidden_at IS NULL
      AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
      AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
           OR NOT EXISTS (
               SELECT 1
               FROM food_recipe_ingredients ri
               WHERE ri.recipe_id = r.id
                 AND ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_equipment e
          WHERE e.recipe_id = r.id
            AND NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[])))
      AND NOT EXISTS (
          SELECT 1
          FROM food_recipe_feedback f
          JOIN food_recipes r2 ON r2.id = f.recipe_id
          JOIN workspace_members m ON m.workspace_id = f.workspace_id AND m.user_id = f.user_id
          WHERE f.workspace_id = sqlc.arg(workspace_id)::uuid
            AND f.never_suggest
            AND coalesce(r2.canonical_id, r2.id) = r.id)
) t
ORDER BY rating_bayes DESC, views DESC NULLS LAST, id
LIMIT sqlc.arg(known_limit)::int;

-- name: ListSuggestRecentEntries :many
-- Planned and cooked entries in the window around the week, by duplicate
-- group. Skipped entries do not count (DESIGN §4). Recipes that are gone
-- have no group and are skipped by the join.
SELECT coalesce(r.canonical_id, r.id) AS group_id, e.day, e.status
FROM food_plan_entries e
JOIN food_recipes r ON r.id = e.recipe_id
WHERE e.workspace_id = $1
  AND e.day >= $2
  AND e.day <= $3
  AND e.status IN ('planned', 'cooked');

-- name: ListSuggestStars :many
-- The family average of every rated recipe among the ids: one row per recipe
-- with at least one star from a current member.
SELECT f.recipe_id, avg(f.stars)::float8 AS stars_avg
FROM food_recipe_feedback f
JOIN workspace_members m ON m.workspace_id = f.workspace_id AND m.user_id = f.user_id
WHERE f.workspace_id = $1
  AND f.recipe_id = ANY(sqlc.arg(ids)::uuid[])
  AND f.stars IS NOT NULL
GROUP BY f.recipe_id;

-- name: ListSuggestMemberTastes :many
-- What the scoring needs from every current member: allergens (unused here,
-- the SQL pool already filtered them), never-eat and disliked ingredients,
-- and the notes with their reason tags. Whoever left the space is gone with
-- the join.
SELECT m.user_id,
       coalesce(p.allergens, '{}')::text[] AS allergens,
       coalesce(p.never_ingredients, '{}')::uuid[] AS never_ingredients,
       coalesce(p.dislike_ingredients, '{}')::uuid[] AS dislike_ingredients,
       coalesce(p.notes, '[]')::jsonb AS notes
FROM workspace_members m
LEFT JOIN food_member_prefs p ON p.workspace_id = m.workspace_id AND p.user_id = m.user_id
WHERE m.workspace_id = $1
ORDER BY m.created_at, m.user_id;

-- name: ListSuggestGroups :many
-- The duplicate group of every recipe among the ids (its own id outside
-- groups), for the standing entries the pool did not return.
SELECT id, coalesce(canonical_id, id) AS group_id
FROM food_recipes
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListSuggestKnownDishes :many
-- The liked and avoided known dishes the planner boosts or punishes: the key
-- holds the title lexemes, a recipe matches when its title holds them all
-- (DESIGN §2, matched in Go over the pool keys).
SELECT dedupe_key, kind
FROM food_known_dishes
WHERE dedupe_key <> '';

-- name: ListSuggestSpicy :many
-- The spicy reference ingredients among the ids, for the "spicy" reason tag
-- (DESIGN §4): a dish with one scores -1 per member whose notes say so.
SELECT id
FROM food_ingredients
WHERE id = ANY(sqlc.arg(ids)::uuid[])
  AND spicy;

-- name: ListSuggestFavorites :many
-- The favourite recipes of the space: favourites ignore the repeat window
-- (DESIGN §4).
SELECT recipe_id
FROM food_favorites
WHERE workspace_id = $1;
