-- +goose Up
-- +goose StatementBegin
-- Food: per-day meal schedule (DESIGN §2, §4). food_prefs.meals changes from
-- {"weekday": [...], "weekend": [...]} to {"days": [[...] x7]} (Monday..
-- Sunday), each day a subset of breakfast/lunch/dinner. Snack is removed
-- from the schedule: it is never generated, only placed on demand.
-- Monday..Friday take the old weekday list, Saturday/Sunday the old weekend
-- list; a missing weekday defaults to breakfast/lunch/dinner, a missing
-- weekend to no meals. Values outside breakfast/lunch/dinner (snack) are
-- dropped and each day is written in canonical breakfast/lunch/dinner
-- order without repeats.
WITH src AS (
    SELECT workspace_id,
           CASE
               WHEN jsonb_typeof(meals -> 'weekday') = 'array' THEN meals -> 'weekday'
               ELSE '["breakfast", "lunch", "dinner"]'::jsonb
           END AS weekday,
           CASE
               WHEN jsonb_typeof(meals -> 'weekend') = 'array' THEN meals -> 'weekend'
               ELSE '[]'::jsonb
           END AS weekend
    FROM food_prefs
), filtered AS (
    SELECT workspace_id,
           COALESCE((
               SELECT jsonb_agg(e ORDER BY ord)
               FROM unnest(ARRAY['breakfast', 'lunch', 'dinner']::text[]) WITH ORDINALITY AS t(e, ord)
               WHERE weekday @> jsonb_build_array(e)
           ), '[]'::jsonb) AS weekday,
           COALESCE((
               SELECT jsonb_agg(e ORDER BY ord)
               FROM unnest(ARRAY['breakfast', 'lunch', 'dinner']::text[]) WITH ORDINALITY AS t(e, ord)
               WHERE weekend @> jsonb_build_array(e)
           ), '[]'::jsonb) AS weekend
    FROM src
)
UPDATE food_prefs p
SET meals = jsonb_build_object('days',
        jsonb_build_array(f.weekday, f.weekday, f.weekday, f.weekday, f.weekday, f.weekend, f.weekend))
FROM filtered f
WHERE p.workspace_id = f.workspace_id;

ALTER TABLE food_prefs
    ALTER COLUMN meals SET DEFAULT '{"days": [["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"]]}';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- Back to weekday/weekend: weekday is Monday's list, weekend is Saturday's
-- (per-day differences inside those groups are lost, as the old shape
-- cannot represent them).
UPDATE food_prefs
SET meals = jsonb_build_object(
    'weekday', COALESCE(meals -> 'days' -> 0, '["breakfast", "lunch", "dinner"]'::jsonb),
    'weekend', COALESCE(meals -> 'days' -> 5, '[]'::jsonb));

ALTER TABLE food_prefs
    ALTER COLUMN meals SET DEFAULT '{"weekday": ["breakfast", "lunch", "dinner"], "weekend": ["breakfast", "lunch", "dinner"]}';
-- +goose StatementEnd
