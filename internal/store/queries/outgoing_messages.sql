-- The queue of messages to the messengers (internal/outbox).

-- name: ExistsOutgoingMessage :one
SELECT EXISTS (
    SELECT 1 FROM outgoing_messages
    WHERE user_id = $1 AND dedupe_key = sqlc.arg(dedupe_key)::text
);

-- name: InsertOutgoingMessage :execrows
INSERT INTO outgoing_messages (
    user_id, routes, kind, payload, sent, dedupe_key, dedupe_slot, group_key,
    topic, ref, next_attempt_at, expires_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
    sqlc.arg(now)::timestamptz, sqlc.arg(expires_at)::timestamptz, sqlc.arg(now)::timestamptz
)
ON CONFLICT (user_id, dedupe_key, dedupe_slot) DO NOTHING;

-- name: SupersedeOutgoingMessages :execrows
-- A newer message of the group is about to be queued. A row being sent right
-- now is left alone; RetryOutgoingMessage drops it if that attempt fails.
UPDATE outgoing_messages
SET status = 'superseded', payload = '{}'::jsonb, finished_at = sqlc.arg(now)::timestamptz
WHERE user_id = sqlc.arg(user_id)
  AND group_key = sqlc.arg(group_key)
  AND group_key <> ''
  AND status = 'pending'
  AND (locked_until IS NULL OR locked_until <= sqlc.arg(now)::timestamptz);

-- name: ClaimOutgoingMessages :many
-- The oldest pending row of every lane of one messenger, when it is due. A row
-- that waits for its next attempt or is being sent keeps its lane closed, so
-- the order of a lane never changes. Delivered rows only wait for the feature
-- to record them and close nothing.
WITH heads AS (
    SELECT DISTINCT ON (m.user_id) m.id, m.next_attempt_at, m.locked_until
    FROM outgoing_messages m
    WHERE m.platform = sqlc.arg(platform)::text AND m.status = 'pending'
    ORDER BY m.user_id, m.seq
), due AS (
    SELECT c.id
    FROM (
        SELECT heads.id, heads.next_attempt_at, heads.locked_until FROM heads
        UNION ALL
        SELECT d.id, d.next_attempt_at, d.locked_until
        FROM outgoing_messages d
        WHERE d.platform = sqlc.arg(platform)::text AND d.status = 'delivered'
    ) c
    WHERE c.next_attempt_at <= sqlc.arg(now)::timestamptz
      AND (c.locked_until IS NULL OR c.locked_until <= sqlc.arg(now)::timestamptz)
    ORDER BY c.next_attempt_at
    LIMIT sqlc.arg(batch_size)::int
)
UPDATE outgoing_messages o
SET locked_until = sqlc.arg(lease)::timestamptz
FROM due
WHERE o.id = due.id
  AND o.status IN ('pending', 'delivered')
  AND (o.locked_until IS NULL OR o.locked_until <= sqlc.arg(now)::timestamptz)
RETURNING o.*;

-- name: MarkOutgoingDelivered :execrows
UPDATE outgoing_messages
SET status = 'delivered', sent = sqlc.arg(sent), attempts = 0, last_error = NULL
WHERE id = sqlc.arg(id) AND locked_until = sqlc.arg(lease)::timestamptz;

-- name: FinishOutgoingMessage :execrows
UPDATE outgoing_messages
SET status = sqlc.arg(status), payload = '{}'::jsonb, locked_until = NULL,
    last_error = sqlc.arg(last_error), finished_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id) AND locked_until = sqlc.arg(lease)::timestamptz;

-- name: RetryOutgoingMessage :one
-- A failed attempt: try again later, unless a newer message of the group has
-- been queued meanwhile.
UPDATE outgoing_messages o
SET status = CASE WHEN n.newer THEN 'superseded' ELSE o.status END,
    payload = CASE WHEN n.newer THEN '{}'::jsonb ELSE o.payload END,
    finished_at = CASE WHEN n.newer THEN sqlc.arg(now)::timestamptz END,
    routes = sqlc.arg(routes)::text[],
    attempts = o.attempts + 1,
    next_attempt_at = sqlc.arg(next_attempt_at)::timestamptz,
    locked_until = NULL,
    last_error = sqlc.arg(last_error)
FROM (
    SELECT c.id, (c.status = 'pending' AND c.group_key <> '' AND EXISTS (
        SELECT 1 FROM outgoing_messages x
        WHERE x.user_id = c.user_id AND x.group_key = c.group_key AND x.created_at > c.created_at
    ))::boolean AS newer
    FROM outgoing_messages c
    WHERE c.id = sqlc.arg(id)
) n
WHERE o.id = n.id AND o.locked_until = sqlc.arg(lease)::timestamptz
RETURNING o.status;

-- name: MoveOutgoingToFallback :many
-- The messenger of a lane does not answer: the waiting messages that may go
-- another way leave the lane together, so they stay in order.
UPDATE outgoing_messages
SET routes = routes[2:] || routes[1:1],
    attempts = attempts + 1,
    next_attempt_at = sqlc.arg(now)::timestamptz
WHERE user_id = sqlc.arg(user_id)
  AND platform = sqlc.arg(platform)
  AND id <> sqlc.arg(id) -- it has just been moved itself
  AND status = 'pending'
  AND cardinality(routes) > 1
  AND (locked_until IS NULL OR locked_until <= sqlc.arg(now)::timestamptz)
RETURNING id;

-- name: ExpireOutgoingMessages :many
-- Rows nobody claims: the lane is closed by an older row, or the messenger is
-- not configured any more.
UPDATE outgoing_messages
SET status = CASE WHEN status = 'delivered' THEN 'done' ELSE 'failed' END,
    payload = '{}'::jsonb, locked_until = NULL,
    last_error = coalesce(last_error, 'expired'), finished_at = sqlc.arg(now)::timestamptz
WHERE status IN ('pending', 'delivered')
  AND expires_at <= sqlc.arg(now)::timestamptz
  AND (locked_until IS NULL OR locked_until <= sqlc.arg(now)::timestamptz)
RETURNING *;

-- name: DeleteFinishedOutgoingMessages :execrows
DELETE FROM outgoing_messages
WHERE finished_at < sqlc.arg(before)::timestamptz;
