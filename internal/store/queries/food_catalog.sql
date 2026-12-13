-- name: ListFoodSources :many
SELECT * FROM food_sources
ORDER BY code;

-- name: ListFoodCuisines :many
SELECT * FROM food_cuisines
ORDER BY code;

-- name: FindFoodIngredients :many
-- Ingredients whose name or a synonym is close to the folded word (ё as е,
-- lower case; callers fold with the same rules as craft_search_text). The
-- % operator uses the trigram indexes, similarity() orders the matches.
SELECT i.id, i.name, i.aisle,
       greatest(
           similarity(craft_search_text(i.name), sqlc.arg(word)::text),
           similarity(food_synonyms_text(i.synonyms), sqlc.arg(word)::text)
       )::float8 AS score
FROM food_ingredients i
WHERE i.status = 'approved'
  AND (craft_search_text(i.name) % sqlc.arg(word)::text
       OR food_synonyms_text(i.synonyms) % sqlc.arg(word)::text)
ORDER BY score DESC, i.name
LIMIT sqlc.arg(row_limit);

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
