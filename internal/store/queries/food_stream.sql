-- Live-update stream of the food module (docs/food/DESIGN.md §6, story F7-1):
-- presence heartbeats and the pg_notify fan-out. Notifications carry only
-- keys (NOTIFY is limited to 8 KB); the hub rereads the rows.

-- name: NotifyFood :one
-- Delivers the payload to every LISTENing replica. Called inside the
-- transaction that changes the data, so PostgreSQL sends it only after the
-- commit; a rolled-back transaction emits nothing.
SELECT pg_notify('food', $1::text);

-- name: UpsertFoodPresence :exec
-- Heartbeat of an open stream: the member is "in the module".
INSERT INTO food_presence (workspace_id, user_id, last_seen)
VALUES ($1, $2, now())
ON CONFLICT (workspace_id, user_id)
DO UPDATE SET last_seen = now();

-- name: ListFoodPresenceSince :many
-- Members of the space whose stream heartbeat is still fresh: last_seen not
-- older than the cutoff the caller computes from the presence TTL.
SELECT p.user_id,
       COALESCE(u.display_name, '')::text AS display_name
FROM food_presence p
JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = p.user_id
LEFT JOIN users u ON u.id = p.user_id
WHERE p.workspace_id = $1
  AND p.last_seen > $2
ORDER BY p.user_id;

-- name: DeleteFoodPresence :exec
DELETE FROM food_presence
WHERE workspace_id = $1
  AND user_id = $2;
