-- name: FoodFeatureRecipes :many
-- What the features stage reads of a recipe. The nutrition columns are the
-- source's own unless nutrition_computed says the stage wrote them.
SELECT r.id, r.title, r.source_rubrics, r.servings,
       r.kcal, r.protein, r.fat, r.carbs, r.nutrition_computed,
       coalesce((SELECT string_agg(s.text, E'\n' ORDER BY s.pos)
                 FROM food_recipe_steps s WHERE s.recipe_id = r.id), '')::text AS steps
FROM food_recipes r
WHERE r.id = ANY(sqlc.arg(recipe_ids)::uuid[]);

-- name: FoodFeatureLines :many
-- The ingredient lines of recipes with what the reference ingredient says
-- (only an approved one counts; ingredient_id of the other lines stays NULL).
SELECT ri.recipe_id, ri.pos, ri.grams, ri.optional,
       i.id AS matched_id, i.staple, i.protein_kind,
       i.kcal, i.protein, i.fat, i.carbs, i.fiber
FROM food_recipe_ingredients ri
LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id AND i.status = 'approved'
WHERE ri.recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[])
ORDER BY ri.recipe_id, ri.pos;

-- name: FoodApplyRecipeFeatures :exec
-- Writes the result of the features stage for many recipes at once: recipes is
-- a JSON array of {id, dish_type, cuisine, protein_kind, kcal, protein, fat,
-- carbs, fiber, fiber_partial, labels, nutrition_computed}. A recipe that
-- already holds the same values is left untouched.
UPDATE food_recipes r SET
    dish_type = u.dish_type,
    cuisine = u.cuisine,
    protein_kind = u.protein_kind,
    kcal = u.kcal, protein = u.protein, fat = u.fat, carbs = u.carbs, fiber = u.fiber,
    fiber_partial = u.fiber_partial,
    labels = ARRAY(SELECT jsonb_array_elements_text(u.labels)),
    nutrition_computed = u.nutrition_computed
FROM jsonb_to_recordset(sqlc.arg(recipes)::jsonb) AS u(
    id uuid, dish_type text, cuisine text, protein_kind text,
    kcal double precision, protein double precision, fat double precision,
    carbs double precision, fiber double precision, fiber_partial boolean,
    labels jsonb, nutrition_computed boolean
)
WHERE r.id = u.id
  AND (r.dish_type IS DISTINCT FROM u.dish_type
       OR r.cuisine IS DISTINCT FROM u.cuisine
       OR r.protein_kind IS DISTINCT FROM u.protein_kind
       OR r.kcal IS DISTINCT FROM u.kcal
       OR r.protein IS DISTINCT FROM u.protein
       OR r.fat IS DISTINCT FROM u.fat
       OR r.carbs IS DISTINCT FROM u.carbs
       OR r.fiber IS DISTINCT FROM u.fiber
       OR r.fiber_partial IS DISTINCT FROM u.fiber_partial
       OR r.labels IS DISTINCT FROM ARRAY(SELECT jsonb_array_elements_text(u.labels))
       OR r.nutrition_computed IS DISTINCT FROM u.nutrition_computed);

-- name: FoodApplyMainIngredients :exec
-- Marks the main ingredient line of many recipes: lines is a JSON array of
-- {recipe_id, main_pos} (main_pos null: the recipe has none).
UPDATE food_recipe_ingredients t SET is_main = (t.pos = coalesce(u.main_pos, -1))
FROM jsonb_to_recordset(sqlc.arg(lines)::jsonb) AS u(recipe_id uuid, main_pos integer)
WHERE t.recipe_id = u.recipe_id
  AND t.is_main IS DISTINCT FROM (t.pos = coalesce(u.main_pos, -1));

-- name: FoodApplyRecipeEquipment :exec
-- Makes the equipment of the given recipes exactly rows: a JSON array of
-- {recipe_id, code}.
WITH del AS (
    DELETE FROM food_recipe_equipment e
    WHERE e.recipe_id = ANY(sqlc.arg(recipe_ids)::uuid[])
      AND NOT EXISTS (
          SELECT 1 FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS w(recipe_id uuid, code text)
          WHERE w.recipe_id = e.recipe_id AND w.code = e.equipment_code)
)
INSERT INTO food_recipe_equipment (recipe_id, equipment_code)
SELECT u.recipe_id, u.code
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS u(recipe_id uuid, code text)
ON CONFLICT DO NOTHING;

-- name: FoodFeatureReport :one
-- The share of the catalogue recipes with each feature, for the logs.
SELECT count(*)::bigint AS total,
       count(*) FILTER (WHERE kcal IS NOT NULL)::bigint AS with_kcal,
       count(*) FILTER (WHERE fiber IS NOT NULL)::bigint AS with_fiber,
       count(*) FILTER (WHERE 'fiber_high' = ANY(labels))::bigint AS fiber_high,
       count(*) FILTER (WHERE 'low_fat' = ANY(labels))::bigint AS low_fat
FROM food_recipes
WHERE workspace_id IS NULL;
