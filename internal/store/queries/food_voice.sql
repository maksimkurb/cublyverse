-- Voice and import attempt counters of the food module
-- (docs/food/DESIGN.md sections 2 and 7, stories F9-2 and F9-3):
-- one row is written before the external call, a job deletes rows older
-- than a day. F9-3 owns the cleanup; the import story (F3-5, after release)
-- reuses it.

-- name: RecordFoodRateEvent :exec
INSERT INTO food_rate_events (user_id, kind, at)
VALUES ($1, $2, now());

-- name: CountFoodRateEventsSince :one
SELECT count(*) FROM food_rate_events
WHERE user_id = $1
  AND kind = $2
  AND at > $3;

-- name: DeleteFoodRateEventsBefore :execrows
DELETE FROM food_rate_events
WHERE at < $1;
