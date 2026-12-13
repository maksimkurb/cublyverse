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
