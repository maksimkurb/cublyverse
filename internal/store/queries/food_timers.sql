-- Server side cooking timers (docs/food/DESIGN.md, timers).

-- name: CreateFoodTimer :one
INSERT INTO food_timers (workspace_id, user_id, label, seconds, ends_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: ListFoodTimers :many
-- Running timers and the ones that rang and were not dismissed.
SELECT *
FROM food_timers
WHERE workspace_id = $1
  AND cancelled_at IS NULL
ORDER BY ends_at, id;

-- name: CountRunningFoodTimers :one
SELECT count(*)
FROM food_timers
WHERE workspace_id = $1 AND fired_at IS NULL AND cancelled_at IS NULL;

-- name: CancelFoodTimer :many
-- Stops a running timer and dismisses a rung one.
UPDATE food_timers
SET cancelled_at = now()
WHERE id = $1 AND workspace_id = $2 AND cancelled_at IS NULL
RETURNING *;

-- name: GetFoodTimer :one
SELECT *
FROM food_timers
WHERE id = $1;

-- name: AddFoodTimerMessages :one
-- Remembers the chat messages about the timer; the same message only once.
UPDATE food_timers
SET messages = CASE WHEN messages @> sqlc.arg(messages)::jsonb THEN messages
                    ELSE messages || sqlc.arg(messages)::jsonb END
WHERE id = $1
RETURNING *;

-- name: SetFoodTimerSpeakerID :one
UPDATE food_timers
SET speaker_timer_id = $2
WHERE id = $1
RETURNING cancelled_at;

-- name: ClaimDueFoodTimers :many
-- Marks the due timers as rung; one statement, so two replicas never ring the
-- same timer.
UPDATE food_timers
SET fired_at = sqlc.arg(now)::timestamptz
WHERE fired_at IS NULL AND cancelled_at IS NULL AND ends_at <= sqlc.arg(now)::timestamptz
RETURNING *;

-- name: DeleteOldFoodTimers :execrows
DELETE FROM food_timers
WHERE ends_at < $1;

-- name: UpsertFoodTimerPhone :exec
INSERT INTO food_timer_phones (workspace_id, user_id, service, platform)
VALUES ($1, $2, $3, $4)
ON CONFLICT (workspace_id, user_id)
DO UPDATE SET service = excluded.service, platform = excluded.platform;

-- name: GetFoodTimerPhone :one
SELECT *
FROM food_timer_phones
WHERE workspace_id = $1 AND user_id = $2;

-- name: DeleteFoodTimerPhone :exec
DELETE FROM food_timer_phones
WHERE workspace_id = $1 AND user_id = $2;

-- name: ListFoodTimerSpeakers :many
SELECT entity_id
FROM food_timer_speakers
WHERE workspace_id = $1
ORDER BY entity_id;

-- name: DeleteFoodTimerSpeakers :exec
DELETE FROM food_timer_speakers
WHERE workspace_id = $1;

-- name: AddFoodTimerSpeaker :exec
INSERT INTO food_timer_speakers (workspace_id, entity_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ListRunningSpeakerTimers :many
-- The running timers of a space that the speaker counts down too.
SELECT *
FROM food_timers
WHERE workspace_id = $1 AND fired_at IS NULL AND cancelled_at IS NULL AND speaker_timer_id <> '';
