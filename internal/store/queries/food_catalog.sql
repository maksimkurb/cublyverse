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
-- Approved ingredients by word prefix over the folded name and synonyms (ё as
-- е, lower case, like the catalogue index), with a trigram fallback for typos.
-- The caller folds the query with the same rules as craft_search_text. The
-- typo fallback uses explicit similarity cutoffs (not the `%` operators with
-- the database-wide threshold), so one-letter substitutions like «памидор»
-- still find помидор. Order: an exact name or whole phrase; then every word-prefix
-- match by how many recipes use it (recipe_count), so «сала» offers «листья
-- салата» before «салака». Matches in the name or in a one-word synonym go
-- before those inside a longer synonym: «мол» is молоко, not чеснок with its
-- «молодой чеснок». Then the typo matches by similarity, where the
-- count only breaks ties. The extra columns feed the quick-amount hints of the
-- «Дома» and «Купить» add forms (derived server-side, pinned by
-- suggest_qty/suggest_unit when set).
SELECT i.id, i.name, i.aisle, i.protein_kind, i.piece_grams, i.ml_grams,
       i.unit_grams, i.staple, i.spicy, i.suggest_qty, i.suggest_unit
FROM food_ingredients i
CROSS JOIN LATERAL (
    SELECT coalesce(bool_or(t.term = craft_search_text(sqlc.arg(query)::text)
                        AND (t.is_name OR t.term LIKE '% %')), false) AS exact,
           coalesce(bool_or(t.term LIKE craft_search_text(sqlc.arg(query)::text) || '%'
                         OR t.term LIKE '% ' || craft_search_text(sqlc.arg(query)::text) || '%'), false) AS word_start,
           coalesce(bool_or((t.is_name OR t.term NOT LIKE '% %')
                        AND (t.term LIKE craft_search_text(sqlc.arg(query)::text) || '%'
                         OR t.term LIKE '% ' || craft_search_text(sqlc.arg(query)::text) || '%')), false) AS strong
    FROM (SELECT craft_search_text(n) AS term, ord = 1 AS is_name
          FROM unnest(array_prepend(i.name, i.synonyms)) WITH ORDINALITY AS u (n, ord)) t
) m
WHERE i.status = 'approved'
  AND (m.word_start
       OR similarity(craft_search_text(i.name), craft_search_text(sqlc.arg(query)::text)) > 0.2
       OR word_similarity(craft_search_text(sqlc.arg(query)::text), craft_search_text(i.name)) > 0.35
       OR word_similarity(craft_search_text(sqlc.arg(query)::text), food_synonyms_text(i.synonyms)) > 0.35)
ORDER BY m.exact DESC,
         m.strong DESC,
         m.word_start DESC,
         CASE WHEN m.word_start THEN i.recipe_count END DESC,
         CASE WHEN NOT m.word_start THEN
             greatest(similarity(craft_search_text(i.name), craft_search_text(sqlc.arg(query)::text)),
                      word_similarity(craft_search_text(sqlc.arg(query)::text), food_synonyms_text(i.synonyms)))
         END DESC,
         i.recipe_count DESC,
         i.name
LIMIT sqlc.arg(row_limit);

-- name: ListFoodIngredientRefs :many
-- Names, aisles and what the default unit derives from, for a set of
-- ingredient ids, any status: settings show the name even when the reference
-- row has since become a draft.
SELECT id, name, aisle, piece_grams, ml_grams, unit_grams, spicy, suggest_qty, suggest_unit
FROM food_ingredients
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
