-- Tracking of the Telegram shopping widgets (docs/food/DESIGN.md §5). One row
-- per widget message; the state itself is never stored, it is rebuilt from the
-- shopping list on every sync.

-- name: UpsertFoodShoppingWidget :one
-- A resend to the same message (the bot cannot send twice to one message id,
-- but a retry may race) keeps one row per message.
INSERT INTO food_shopping_widgets (workspace_id, user_id, week, platform, conversation_id, remote_message_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (platform, conversation_id, remote_message_id)
DO UPDATE SET workspace_id = excluded.workspace_id,
              user_id = excluded.user_id,
              week = excluded.week,
              updated_at = now()
RETURNING *;

-- name: ListFoodShoppingWidgets :many
-- Every tracked widget of a space, oldest first, with its week: one sync pass
-- rebuilds the state per (week, recipient) from the shopping list.
SELECT *
FROM food_shopping_widgets
WHERE workspace_id = $1
ORDER BY week, created_at, id;

-- name: GetFoodShoppingWidgetByMessage :one
-- A widget query names the message it came from; the row says which space,
-- week and recipient it belongs to.
SELECT *
FROM food_shopping_widgets
WHERE platform = $1
  AND conversation_id = $2
  AND remote_message_id = $3;

-- name: DeleteFoodShoppingWidget :execrows
DELETE FROM food_shopping_widgets
WHERE id = $1;

-- name: DeleteFoodShoppingWidgetsForMember :exec
-- A member who left the space no longer gets updates; their tracked messages
-- are dropped with the membership.
DELETE FROM food_shopping_widgets
WHERE workspace_id = $1
  AND user_id = $2;
