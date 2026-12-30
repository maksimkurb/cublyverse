-- name: SearchFoodRecipesByRating :many
-- Catalogue main versions and the recipes of the space, best rating first.
-- Every filter is a no-op when its "any" value is passed: cuisine '', a NULL
-- max_min, empty labels/dish_types/never_ids/ingredient_ids, has_allergy
-- false. require_equipment false keeps the recipes that miss equipment.
SELECT r.id, r.workspace_id, r.source, r.source_id, r.source_url,
       r.canonical_id, r.rating_value, r.rating_count, r.views, r.likes, r.rating_bayes,
       r.title, r.description, r.cuisine, r.course, r.source_rubrics, r.dish_type, r.protein_kind,
       r.servings, r.total_min, r.image_url,
       r.kcal, r.protein, r.fat, r.carbs, r.fiber, r.fiber_partial, r.labels,
       r.allergens, r.all_matched,
       s.name AS source_name, s.enabled AS source_enabled,
       (SELECT count(*)::bigint FROM food_recipes v WHERE v.canonical_id = r.id) AS variants_count
FROM food_recipes r
JOIN food_sources s ON s.code = r.source
WHERE (r.workspace_id = sqlc.arg(workspace_id)::uuid OR r.workspace_id IS NULL)
  AND (NOT sqlc.arg(mine)::bool OR r.workspace_id = sqlc.arg(workspace_id)::uuid)
  AND r.canonical_id IS NULL
  AND r.hidden_at IS NULL
  AND (NOT sqlc.arg(favorites_only)::bool OR EXISTS (
        SELECT 1 FROM food_favorites fv
        WHERE fv.workspace_id = sqlc.arg(workspace_id)::uuid AND fv.recipe_id = r.id))
  AND (NOT sqlc.arg(rated_by_me)::bool OR EXISTS (
        SELECT 1 FROM food_recipe_feedback fb
        WHERE fb.workspace_id = sqlc.arg(workspace_id)::uuid AND fb.recipe_id = r.id
          AND fb.user_id = sqlc.arg(caller_id)::uuid AND fb.stars IS NOT NULL))
  AND (sqlc.arg(cuisine)::text = '' OR r.cuisine = sqlc.arg(cuisine)::text)
  AND (sqlc.narg(max_min)::int IS NULL OR (r.total_min IS NOT NULL AND r.total_min <= sqlc.narg(max_min)::int))
  AND (sqlc.arg(labels)::text[] = '{}' OR r.labels @> sqlc.arg(labels)::text[])
  AND (sqlc.arg(dish_types)::text[] = '{}' OR r.dish_type = ANY(sqlc.arg(dish_types)::text[]))
  AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
  AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
       OR r.id NOT IN (
           SELECT DISTINCT ri.recipe_id
           FROM food_recipe_ingredients ri
           WHERE ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
  AND (coalesce(array_length(sqlc.arg(ingredient_ids)::uuid[], 1), 0) = 0
       OR r.id IN (
           SELECT ri.recipe_id
           FROM food_recipe_ingredients ri
           WHERE ri.ingredient_id = ANY(sqlc.arg(ingredient_ids)::uuid[])
           GROUP BY ri.recipe_id
           HAVING count(DISTINCT ri.ingredient_id) = array_length(sqlc.arg(ingredient_ids)::uuid[], 1)))
  AND (NOT sqlc.arg(require_equipment)::bool
       OR r.id NOT IN (
           SELECT e.recipe_id
           FROM food_recipe_equipment e
           WHERE NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[]))))
  AND (sqlc.narg(rating_cursor)::float8 IS NULL
       OR r.rating_bayes < sqlc.narg(rating_cursor)::float8
       OR (r.rating_bayes = sqlc.narg(rating_cursor)::float8
           AND (r.views < sqlc.narg(views_cursor)::bigint
                OR (r.views = sqlc.narg(views_cursor)::bigint AND r.id > sqlc.narg(id_cursor)::uuid))))
ORDER BY r.rating_bayes DESC, r.views DESC NULLS LAST, r.id
LIMIT sqlc.arg(page_size)::int;

-- name: SearchFoodRecipesByScore :many
-- The same filters when the query carries text: full-text search or a trigram
-- word in the title, ordered by a score of the full-text rank, the share of
-- recognised products (1 when the query named products, else 0) and the
-- rating. The cursor is the score and id of the last row seen.
SELECT t.id, t.workspace_id, t.source, t.source_id, t.source_url,
       t.canonical_id, t.rating_value, t.rating_count, t.views, t.likes, t.rating_bayes,
       t.title, t.description, t.cuisine, t.course, t.source_rubrics, t.dish_type, t.protein_kind,
       t.servings, t.total_min, t.image_url,
       t.kcal, t.protein, t.fat, t.carbs, t.fiber, t.fiber_partial, t.labels,
       t.allergens, t.all_matched,
       t.source_name, t.source_enabled, t.variants_count, t.score
FROM (
    SELECT r.id, r.workspace_id, r.source, r.source_id, r.source_url,
           r.canonical_id, r.rating_value, r.rating_count, r.views, r.likes, r.rating_bayes,
           r.title, r.description, r.cuisine, r.course, r.source_rubrics, r.dish_type, r.protein_kind,
           r.servings, r.total_min, r.image_url,
           r.kcal, r.protein, r.fat, r.carbs, r.fiber, r.fiber_partial, r.labels,
           r.allergens, r.all_matched,
           s.name AS source_name, s.enabled AS source_enabled,
           (SELECT count(*)::bigint FROM food_recipes v WHERE v.canonical_id = r.id) AS variants_count,
           (ts_rank(r.search, websearch_to_tsquery('russian', craft_search_text(sqlc.arg(query_text)::text)))::float8 * 2
            + (CASE WHEN coalesce(array_length(sqlc.arg(ingredient_ids)::uuid[], 1), 0) > 0 THEN 1 ELSE 0 END)::float8
            + r.rating_bayes / 5)::float8 AS score
    FROM food_recipes r
    JOIN food_sources s ON s.code = r.source
    WHERE (r.workspace_id = sqlc.arg(workspace_id)::uuid OR r.workspace_id IS NULL)
  AND (NOT sqlc.arg(mine)::bool OR r.workspace_id = sqlc.arg(workspace_id)::uuid)
      AND r.canonical_id IS NULL
      AND r.hidden_at IS NULL
      AND (r.search @@ websearch_to_tsquery('russian', craft_search_text(sqlc.arg(query_text)::text))
           OR craft_search_text(r.title) % craft_search_text(sqlc.arg(query_text)::text))
      AND (NOT sqlc.arg(favorites_only)::bool OR EXISTS (
        SELECT 1 FROM food_favorites fv
        WHERE fv.workspace_id = sqlc.arg(workspace_id)::uuid AND fv.recipe_id = r.id))
  AND (NOT sqlc.arg(rated_by_me)::bool OR EXISTS (
        SELECT 1 FROM food_recipe_feedback fb
        WHERE fb.workspace_id = sqlc.arg(workspace_id)::uuid AND fb.recipe_id = r.id
          AND fb.user_id = sqlc.arg(caller_id)::uuid AND fb.stars IS NOT NULL))
  AND (sqlc.arg(cuisine)::text = '' OR r.cuisine = sqlc.arg(cuisine)::text)
      AND (sqlc.narg(max_min)::int IS NULL OR (r.total_min IS NOT NULL AND r.total_min <= sqlc.narg(max_min)::int))
      AND (sqlc.arg(labels)::text[] = '{}' OR r.labels @> sqlc.arg(labels)::text[])
      AND (sqlc.arg(dish_types)::text[] = '{}' OR r.dish_type = ANY(sqlc.arg(dish_types)::text[]))
      AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
      AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
           OR r.id NOT IN (
               SELECT DISTINCT ri.recipe_id
               FROM food_recipe_ingredients ri
               WHERE ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
      AND (coalesce(array_length(sqlc.arg(ingredient_ids)::uuid[], 1), 0) = 0
           OR r.id IN (
               SELECT ri.recipe_id
               FROM food_recipe_ingredients ri
               WHERE ri.ingredient_id = ANY(sqlc.arg(ingredient_ids)::uuid[])
               GROUP BY ri.recipe_id
               HAVING count(DISTINCT ri.ingredient_id) = array_length(sqlc.arg(ingredient_ids)::uuid[], 1)))
      AND (NOT sqlc.arg(require_equipment)::bool
           OR r.id NOT IN (
               SELECT e.recipe_id
               FROM food_recipe_equipment e
               WHERE NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[]))))
) t
WHERE (sqlc.narg(score_cursor)::float8 IS NULL
       OR t.score < sqlc.narg(score_cursor)::float8
       OR (t.score = sqlc.narg(score_cursor)::float8
           AND (t.views < sqlc.narg(views_cursor)::bigint
                OR (t.views = sqlc.narg(views_cursor)::bigint AND t.id > sqlc.narg(id_cursor)::uuid))))
ORDER BY t.score DESC, t.views DESC NULLS LAST, t.id
LIMIT sqlc.arg(page_size)::int;

-- name: CountFoodRecipesMissingEquipment :one
-- How many matches of the rating search are hidden for missing equipment, so
-- the list can say "N hidden". Same filters as SearchFoodRecipesByRating.
SELECT count(*)::bigint AS missing
FROM food_recipes r
WHERE (r.workspace_id = sqlc.arg(workspace_id)::uuid OR r.workspace_id IS NULL)
  AND (NOT sqlc.arg(mine)::bool OR r.workspace_id = sqlc.arg(workspace_id)::uuid)
  AND r.canonical_id IS NULL
  AND r.hidden_at IS NULL
  AND (NOT sqlc.arg(favorites_only)::bool OR EXISTS (
        SELECT 1 FROM food_favorites fv
        WHERE fv.workspace_id = sqlc.arg(workspace_id)::uuid AND fv.recipe_id = r.id))
  AND (NOT sqlc.arg(rated_by_me)::bool OR EXISTS (
        SELECT 1 FROM food_recipe_feedback fb
        WHERE fb.workspace_id = sqlc.arg(workspace_id)::uuid AND fb.recipe_id = r.id
          AND fb.user_id = sqlc.arg(caller_id)::uuid AND fb.stars IS NOT NULL))
  AND (sqlc.arg(cuisine)::text = '' OR r.cuisine = sqlc.arg(cuisine)::text)
  AND (sqlc.narg(max_min)::int IS NULL OR (r.total_min IS NOT NULL AND r.total_min <= sqlc.narg(max_min)::int))
  AND (sqlc.arg(labels)::text[] = '{}' OR r.labels @> sqlc.arg(labels)::text[])
  AND (sqlc.arg(dish_types)::text[] = '{}' OR r.dish_type = ANY(sqlc.arg(dish_types)::text[]))
  AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
  AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
       OR r.id NOT IN (
           SELECT DISTINCT ri.recipe_id
           FROM food_recipe_ingredients ri
           WHERE ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
  AND (coalesce(array_length(sqlc.arg(ingredient_ids)::uuid[], 1), 0) = 0
       OR r.id IN (
           SELECT ri.recipe_id
           FROM food_recipe_ingredients ri
           WHERE ri.ingredient_id = ANY(sqlc.arg(ingredient_ids)::uuid[])
           GROUP BY ri.recipe_id
           HAVING count(DISTINCT ri.ingredient_id) = array_length(sqlc.arg(ingredient_ids)::uuid[], 1)))
  AND r.id IN (
      SELECT e.recipe_id
      FROM food_recipe_equipment e
      WHERE NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[])));

-- name: CountFoodRecipesMissingEquipmentByScore :one
-- How many matches of the text search are hidden for missing equipment.
SELECT count(*)::bigint AS missing
FROM food_recipes r
WHERE (r.workspace_id = sqlc.arg(workspace_id)::uuid OR r.workspace_id IS NULL)
  AND (NOT sqlc.arg(mine)::bool OR r.workspace_id = sqlc.arg(workspace_id)::uuid)
  AND r.canonical_id IS NULL
  AND r.hidden_at IS NULL
  AND (r.search @@ websearch_to_tsquery('russian', craft_search_text(sqlc.arg(query_text)::text))
       OR craft_search_text(r.title) % craft_search_text(sqlc.arg(query_text)::text))
  AND (NOT sqlc.arg(favorites_only)::bool OR EXISTS (
        SELECT 1 FROM food_favorites fv
        WHERE fv.workspace_id = sqlc.arg(workspace_id)::uuid AND fv.recipe_id = r.id))
  AND (NOT sqlc.arg(rated_by_me)::bool OR EXISTS (
        SELECT 1 FROM food_recipe_feedback fb
        WHERE fb.workspace_id = sqlc.arg(workspace_id)::uuid AND fb.recipe_id = r.id
          AND fb.user_id = sqlc.arg(caller_id)::uuid AND fb.stars IS NOT NULL))
  AND (sqlc.arg(cuisine)::text = '' OR r.cuisine = sqlc.arg(cuisine)::text)
  AND (sqlc.narg(max_min)::int IS NULL OR (r.total_min IS NOT NULL AND r.total_min <= sqlc.narg(max_min)::int))
  AND (sqlc.arg(labels)::text[] = '{}' OR r.labels @> sqlc.arg(labels)::text[])
  AND (sqlc.arg(dish_types)::text[] = '{}' OR r.dish_type = ANY(sqlc.arg(dish_types)::text[]))
  AND (NOT sqlc.arg(has_allergy)::bool OR (r.all_matched AND NOT (r.allergens && sqlc.arg(allergens)::text[])))
  AND (coalesce(array_length(sqlc.arg(never_ids)::uuid[], 1), 0) = 0
       OR r.id NOT IN (
           SELECT DISTINCT ri.recipe_id
           FROM food_recipe_ingredients ri
           WHERE ri.ingredient_id = ANY(sqlc.arg(never_ids)::uuid[])))
  AND (coalesce(array_length(sqlc.arg(ingredient_ids)::uuid[], 1), 0) = 0
       OR r.id IN (
           SELECT ri.recipe_id
           FROM food_recipe_ingredients ri
           WHERE ri.ingredient_id = ANY(sqlc.arg(ingredient_ids)::uuid[])
           GROUP BY ri.recipe_id
           HAVING count(DISTINCT ri.ingredient_id) = array_length(sqlc.arg(ingredient_ids)::uuid[], 1)))
  AND r.id IN (
      SELECT e.recipe_id
      FROM food_recipe_equipment e
      WHERE NOT (e.equipment_code = ANY(sqlc.arg(equipment)::text[])));

-- name: FoodRecipeCardByID :one
-- One recipe of the catalogue or the space, even hidden or unsafe: the card
-- opens by link with a warning instead of hiding.
SELECT r.*, s.name AS source_name, s.enabled AS source_enabled
FROM food_recipes r
JOIN food_sources s ON s.code = r.source
WHERE r.id = $1
  AND (r.workspace_id = $2 OR r.workspace_id IS NULL);

-- name: FoodRecipePhotosByIDs :many
-- Photo inputs of many recipes at once (source and stored photo) for the
-- slot alternatives: one query for the ranked few, never one per recipe.
SELECT r.id, r.source, r.image_url
FROM food_recipes r
WHERE r.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: FoodRecipesBriefByIDs :many
-- Brief facts of many recipes at once (title, time, photo inputs) for the
-- ready-made swap options of plan entries: one query for the whole week.
SELECT r.id, r.title, r.total_min, r.source, r.image_url
FROM food_recipes r
WHERE r.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: FoodRecipeCardLines :many
-- Ingredient lines of the card with what the reference table says about each
-- recognised ingredient.
SELECT ri.recipe_id, ri.pos, ri.group_name, ri.ingredient_id,
       i.name AS ingredient_name, ri.raw, ri.qty, ri.qty_max, ri.unit, ri.grams,
       ri.optional, ri.is_main,
       coalesce(i.staple, false)::boolean AS staple,
       i.piece_grams, i.ml_grams, i.unit_grams, i.suggest_unit
FROM food_recipe_ingredients ri
LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id
WHERE ri.recipe_id = $1
ORDER BY ri.pos;

-- name: FoodRecipeCardSteps :many
-- Steps of the card in order, with the LLM markup when the recipe has it
-- (F2-7): the annotated text, the ingredient refs and the timers.
SELECT pos, text, text_annotated, refs, timers, image_url
FROM food_recipe_steps
WHERE recipe_id = $1
ORDER BY pos;

-- name: FoodRecipeCardEquipment :many
-- Equipment codes of the card, in order.
SELECT equipment_code
FROM food_recipe_equipment
WHERE recipe_id = $1
ORDER BY equipment_code;

-- name: FoodRecipeCardSiblings :many
-- Other versions of the dish group (without the recipe itself), best first
-- by rating, then views, then id.
SELECT r.id, r.title, r.rating_bayes, r.rating_count, r.views, s.name AS source_name
FROM food_recipes r
JOIN food_sources s ON s.code = r.source
WHERE r.canonical_id = $1
  AND r.id <> $2
  AND r.hidden_at IS NULL
ORDER BY r.rating_bayes DESC, r.views DESC NULLS LAST, r.id;

-- name: FoodIngredientNamesByIDs :many
-- Names of reference ingredients, for matching "never eat" against raw lines.
SELECT id, name
FROM food_ingredients
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: FoodRecipeEquipmentByIDs :many
-- Equipment codes of many recipes at once, for the search page.
SELECT recipe_id, equipment_code
FROM food_recipe_equipment
WHERE recipe_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY recipe_id, equipment_code;

-- name: FoodSearchSafetyLines :many
-- Raw lines of many recipes at once, for the "never eat" text check.
SELECT recipe_id, ingredient_id, raw
FROM food_recipe_ingredients
WHERE recipe_id = ANY(sqlc.arg(ids)::uuid[]);
