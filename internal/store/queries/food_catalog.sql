-- name: ListFoodSources :many
SELECT * FROM food_sources
ORDER BY code;

-- name: ListFoodCuisines :many
SELECT * FROM food_cuisines
ORDER BY code;

-- name: FindFoodIngredients :many
-- Ingredients whose name or a synonym is close to the folded word (ё as е,
-- lower case; callers fold with the same rules as craft_search_text). The
-- % and <% operators use the trigram indexes. The synonyms are one long
-- string, so they are matched with word_similarity (the word against the
-- best-fitting part of the text) - plain similarity would drown a one-word
-- synonym such as "буряк" in its neighbours.
SELECT i.id, i.name, i.aisle,
       greatest(
           similarity(craft_search_text(i.name), sqlc.arg(word)::text),
           word_similarity(sqlc.arg(word)::text, food_synonyms_text(i.synonyms))
       )::float8 AS score
FROM food_ingredients i
WHERE i.status = 'approved'
  AND (craft_search_text(i.name) % sqlc.arg(word)::text
       OR sqlc.arg(word)::text <% food_synonyms_text(i.synonyms))
ORDER BY score DESC, i.name
LIMIT sqlc.arg(row_limit);

-- name: SearchFoodIngredients :many
-- Approved ingredients by prefix over the folded name and synonyms (ё as е,
-- lower case, like the catalogue index), with a trigram fallback for typos.
-- The caller folds the query with the same rules as craft_search_text. The
-- typo fallback uses explicit similarity cutoffs (not the `%` operators with
-- the database-wide threshold), so one-letter substitutions like «памидор»
-- still find помидор. The extra columns feed the quick-amount hints of the
-- «Дома» and «Купить» add forms (derived server-side, pinned by
-- suggest_qty/suggest_unit when set).
SELECT i.id, i.name, i.aisle, i.protein_kind, i.piece_grams, i.ml_grams,
       i.unit_grams, i.staple, i.spicy, i.suggest_qty, i.suggest_unit
FROM food_ingredients i
WHERE i.status = 'approved'
  AND (craft_search_text(i.name) LIKE craft_search_text(sqlc.arg(query)::text) || '%'
       OR craft_search_text(i.name) LIKE '% ' || craft_search_text(sqlc.arg(query)::text) || '%'
       OR EXISTS (SELECT 1 FROM unnest(i.synonyms) AS s
                  WHERE craft_search_text(s) LIKE craft_search_text(sqlc.arg(query)::text) || '%'
                     OR craft_search_text(s) LIKE '% ' || craft_search_text(sqlc.arg(query)::text) || '%')
       OR similarity(craft_search_text(i.name), craft_search_text(sqlc.arg(query)::text)) > 0.2
       OR word_similarity(craft_search_text(sqlc.arg(query)::text), craft_search_text(i.name)) > 0.35
       OR word_similarity(craft_search_text(sqlc.arg(query)::text), food_synonyms_text(i.synonyms)) > 0.35)
ORDER BY (craft_search_text(i.name) LIKE craft_search_text(sqlc.arg(query)::text) || '%') DESC,
         greatest(similarity(craft_search_text(i.name), craft_search_text(sqlc.arg(query)::text)),
                 word_similarity(craft_search_text(sqlc.arg(query)::text), food_synonyms_text(i.synonyms))) DESC,
         i.name
LIMIT sqlc.arg(row_limit);

-- name: ListFoodIngredientRefs :many
-- Names and aisles for a set of ingredient ids, any status: settings show the
-- name even when the reference row has since become a draft.
SELECT id, name, aisle FROM food_ingredients
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: SearchFoodRecipeTitles :many
-- Catalogue recipes (main versions only) by full-text rank, then by how close
-- the title is to the query; both signals are normalised like the index.
SELECT r.id, r.title, r.rating_bayes,
       ts_rank(r.search, websearch_to_tsquery('russian', craft_search_text(sqlc.arg(query)::text)))::float8 AS rank,
       similarity(craft_search_text(r.title), craft_search_text(sqlc.arg(query)::text))::float8 AS closeness
FROM food_recipes r
WHERE r.workspace_id IS NULL
  AND r.canonical_id IS NULL
  AND r.hidden_at IS NULL
  AND (r.search @@ websearch_to_tsquery('russian', craft_search_text(sqlc.arg(query)::text))
       OR craft_search_text(r.title) % craft_search_text(sqlc.arg(query)::text))
ORDER BY rank DESC, closeness DESC, r.id
LIMIT sqlc.arg(row_limit);
