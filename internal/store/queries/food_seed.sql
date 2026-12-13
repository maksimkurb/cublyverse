-- Idempotent reference-data upserts for `cublyverse food seed`. Every upsert
-- touches a row only when a value differs, so RETURNING yields a row for an
-- insert (inserted = true) or a real update (false) and no row for an
-- unchanged one (pgx.ErrNoRows).

-- name: SeedFoodSource :one
-- `enabled` is an operator switch (`food source disable`), so a seed never
-- resets it.
INSERT INTO food_sources (code, name, attribution)
VALUES (sqlc.arg(code), sqlc.arg(name), sqlc.arg(attribution))
ON CONFLICT (code) DO UPDATE SET name = excluded.name, attribution = excluded.attribution
WHERE (food_sources.name, food_sources.attribution) IS DISTINCT FROM (excluded.name, excluded.attribution)
RETURNING (xmax = 0)::boolean AS inserted;

-- name: SeedFoodAisle :one
INSERT INTO food_aisles (code, name, sort)
VALUES (sqlc.arg(code), sqlc.arg(name), sqlc.arg(sort))
ON CONFLICT (code) DO UPDATE SET name = excluded.name, sort = excluded.sort
WHERE (food_aisles.name, food_aisles.sort) IS DISTINCT FROM (excluded.name, excluded.sort)
RETURNING (xmax = 0)::boolean AS inserted;

-- name: SeedFoodEquipment :one
INSERT INTO food_equipment (code, name, sort)
VALUES (sqlc.arg(code), sqlc.arg(name), sqlc.arg(sort))
ON CONFLICT (code) DO UPDATE SET name = excluded.name, sort = excluded.sort
WHERE (food_equipment.name, food_equipment.sort) IS DISTINCT FROM (excluded.name, excluded.sort)
RETURNING (xmax = 0)::boolean AS inserted;

-- name: SeedFoodCuisine :one
INSERT INTO food_cuisines (code, name, familiar)
VALUES (sqlc.arg(code), sqlc.arg(name), sqlc.arg(familiar))
ON CONFLICT (code) DO UPDATE SET name = excluded.name, familiar = excluded.familiar
WHERE (food_cuisines.name, food_cuisines.familiar) IS DISTINCT FROM (excluded.name, excluded.familiar)
RETURNING (xmax = 0)::boolean AS inserted;

-- name: SeedFoodIngredient :one
INSERT INTO food_ingredients (name, synonyms, aisle, protein_kind, piece_grams, ml_grams, unit_grams, staple, spicy,
                              kcal, protein, fat, carbs, fiber, allergens, fdc_id, default_shelf_days, suggest_qty, suggest_unit, status)
VALUES (sqlc.arg(name), sqlc.arg(synonyms)::text[], sqlc.arg(aisle), sqlc.arg(protein_kind),
        sqlc.narg(piece_grams), sqlc.narg(ml_grams), sqlc.arg(unit_grams)::jsonb, sqlc.arg(staple), sqlc.arg(spicy),
        sqlc.narg(kcal), sqlc.narg(protein), sqlc.narg(fat), sqlc.narg(carbs), sqlc.narg(fiber),
        sqlc.arg(allergens)::text[], sqlc.narg(fdc_id), sqlc.narg(default_shelf_days),
        sqlc.narg(suggest_qty), sqlc.narg(suggest_unit), sqlc.arg(status))
ON CONFLICT (name) DO UPDATE SET
    synonyms = excluded.synonyms, aisle = excluded.aisle, protein_kind = excluded.protein_kind,
    piece_grams = excluded.piece_grams, ml_grams = excluded.ml_grams, unit_grams = excluded.unit_grams, staple = excluded.staple,
    spicy = excluded.spicy, kcal = excluded.kcal, protein = excluded.protein, fat = excluded.fat,
    carbs = excluded.carbs, fiber = excluded.fiber, allergens = excluded.allergens,
    fdc_id = excluded.fdc_id, default_shelf_days = excluded.default_shelf_days, status = excluded.status,
    suggest_qty = excluded.suggest_qty, suggest_unit = excluded.suggest_unit
WHERE (food_ingredients.synonyms, food_ingredients.aisle, food_ingredients.protein_kind,
       food_ingredients.piece_grams, food_ingredients.ml_grams, food_ingredients.unit_grams, food_ingredients.staple,
       food_ingredients.spicy, food_ingredients.kcal, food_ingredients.protein, food_ingredients.fat,
       food_ingredients.carbs, food_ingredients.fiber, food_ingredients.allergens,
       food_ingredients.fdc_id, food_ingredients.default_shelf_days, food_ingredients.status,
       food_ingredients.suggest_qty, food_ingredients.suggest_unit)
      IS DISTINCT FROM
      (excluded.synonyms, excluded.aisle, excluded.protein_kind, excluded.piece_grams, excluded.ml_grams,
       excluded.unit_grams, excluded.staple, excluded.spicy, excluded.kcal, excluded.protein, excluded.fat, excluded.carbs,
       excluded.fiber, excluded.allergens, excluded.fdc_id, excluded.default_shelf_days, excluded.status,
       excluded.suggest_qty, excluded.suggest_unit)
RETURNING (xmax = 0)::boolean AS inserted;

-- name: FoodDishKey :one
-- The lexemes of a title, sorted and joined by a space, without the filler
-- words "рецепт", "классический", "домашний" (DESIGN §2, §3).
SELECT coalesce(
    (SELECT string_agg(l, ' ' ORDER BY l)
     FROM unnest(tsvector_to_array(to_tsvector('russian', craft_search_text(sqlc.arg(title)::text)))) AS l
     WHERE l <> ALL (tsvector_to_array(to_tsvector('russian', 'рецепт классический домашний')))),
    '')::text AS dedupe_key;

-- name: SeedFoodKnownDish :one
INSERT INTO food_known_dishes (dedupe_key, title, kind)
VALUES (sqlc.arg(dedupe_key), sqlc.arg(title), sqlc.arg(kind))
ON CONFLICT (dedupe_key) DO UPDATE SET title = excluded.title, kind = excluded.kind
WHERE (food_known_dishes.title, food_known_dishes.kind) IS DISTINCT FROM (excluded.title, excluded.kind)
RETURNING (xmax = 0)::boolean AS inserted;

-- name: CountFoodSourcesNotIn :one
SELECT count(*) FROM food_sources WHERE code <> ALL(sqlc.arg(codes)::text[]);

-- name: CountFoodAislesNotIn :one
SELECT count(*) FROM food_aisles WHERE code <> ALL(sqlc.arg(codes)::text[]);

-- name: CountFoodEquipmentNotIn :one
SELECT count(*) FROM food_equipment WHERE code <> ALL(sqlc.arg(codes)::text[]);

-- name: CountFoodCuisinesNotIn :one
SELECT count(*) FROM food_cuisines WHERE code <> ALL(sqlc.arg(codes)::text[]);

-- name: CountFoodIngredientsNotIn :one
-- Importer drafts are not seed rows, so only approved ones count as removed.
SELECT count(*) FROM food_ingredients WHERE status = 'approved' AND name <> ALL(sqlc.arg(names)::text[]);

-- name: CountFoodKnownDishesNotIn :one
SELECT count(*) FROM food_known_dishes WHERE dedupe_key <> ALL(sqlc.arg(keys)::text[]);

-- name: FoodIngredientNutrientShare :one
SELECT count(*) AS total,
       count(*) FILTER (WHERE kcal IS NOT NULL AND protein IS NOT NULL AND fat IS NOT NULL AND carbs IS NOT NULL) AS with_nutrients
FROM food_ingredients;
