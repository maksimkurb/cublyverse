-- Tracking of the live «Купить» messages (docs/food/DESIGN.md §5). One row per
-- sent message; the text is rebuilt from the shopping list on every sync and
-- never stored.

-- name: UpsertFoodShoppingLiveMessage :one
-- A retry that races with itself keeps one row per message.
INSERT INTO food_shopping_live_messages (workspace_id, user_id, week, platform, conversation_id, remote_message_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (platform, conversation_id, remote_message_id)
DO UPDATE SET workspace_id = excluded.workspace_id,
              user_id = excluded.user_id,
              week = excluded.week,
              updated_at = now()
RETURNING *;

-- name: ListFoodShoppingLiveMessages :many
-- Every tracked message of a space, oldest first, so a sync pass can rebuild
-- the text per (week, recipient) once.
SELECT *
FROM food_shopping_live_messages
WHERE workspace_id = $1
ORDER BY week, created_at, id;

-- name: DeleteFoodShoppingLiveMessage :execrows
DELETE FROM food_shopping_live_messages
WHERE id = $1;

-- name: DeleteExpiredFoodShoppingLiveMessages :execrows
-- Messages older than the edit window are no longer updated.
DELETE FROM food_shopping_live_messages
WHERE workspace_id = $1
  AND created_at < $2;

-- name: DeleteFoodShoppingLiveMessagesForMember :exec
-- A member who left the space no longer gets updates; their tracked messages
-- are dropped with the membership.
DELETE FROM food_shopping_live_messages
WHERE workspace_id = $1
  AND user_id = $2;
