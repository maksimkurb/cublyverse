-- name: CreateReminder :one
INSERT INTO reminders (
    user_id,
    message,
    timezone,
    schedule_kind,
    schedule_days,
    time_hhmm,
    repeat_minutes,
    enabled,
    next_due_at,
    interval_count,
    month_week_position,
    month_weekday,
    start_date,
    end_kind,
    end_date,
    end_count,
    workspace_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
)
RETURNING *;

-- name: GetReminder :one
-- Membership of the reminder's space is part of the lookup: a foreign id is
-- indistinguishable from an unknown one.
SELECT r.* FROM reminders r
WHERE r.id = sqlc.arg(id)::uuid
  AND EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      );

-- name: LockReminder :one
-- GetReminder that also locks the row, so a partial change is applied to the
-- rule as it is stored now.
SELECT r.* FROM reminders r
WHERE r.id = sqlc.arg(id)::uuid
  AND EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      )
FOR UPDATE OF r;

-- name: ListReminders :many
-- Reminders of every space of the user, or of one space when workspace_id is
-- given.
SELECT r.* FROM reminders r
WHERE (sqlc.narg(workspace_id)::uuid IS NULL OR r.workspace_id = sqlc.narg(workspace_id)::uuid)
  AND EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      )
ORDER BY r.time_hhmm, r.created_at, r.id;

-- name: UpdateReminder :one
-- A full replacement of the rule (PUT semantics). The membership check makes a
-- foreign id answer with no rows. The fired counter and the finished marker are
-- reset: a changed recurrence is a new cycle, exactly as the first one.
UPDATE reminders r
SET message             = sqlc.arg(message),
    timezone            = sqlc.arg(timezone),
    schedule_kind       = sqlc.arg(schedule_kind),
    schedule_days       = sqlc.arg(schedule_days),
    time_hhmm           = sqlc.arg(time_hhmm),
    repeat_minutes      = sqlc.arg(repeat_minutes),
    enabled             = sqlc.arg(enabled),
    next_due_at         = sqlc.arg(next_due_at),
    interval_count      = sqlc.arg(interval_count),
    month_week_position = sqlc.arg(month_week_position),
    month_weekday       = sqlc.arg(month_weekday),
    start_date          = sqlc.arg(start_date),
    end_kind            = sqlc.arg(end_kind),
    end_date            = sqlc.arg(end_date),
    end_count           = sqlc.arg(end_count),
    workspace_id        = sqlc.arg(workspace_id),
    occurrences_fired   = 0,
    finished_at         = NULL,
    updated_at          = now()
WHERE r.id = sqlc.arg(id)::uuid
  AND EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      )
RETURNING r.*;

-- name: DeleteReminder :execrows
DELETE FROM reminders r
WHERE r.id = sqlc.arg(id)::uuid
  AND EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      );

-- name: ClearReminderRecipients :exec
DELETE FROM reminder_recipients
WHERE reminder_id = $1;

-- name: AddReminderRecipient :exec
INSERT INTO reminder_recipients (reminder_id, user_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ListReminderRecipients :many
-- Chosen recipients that are still members of the reminder's space.
SELECT rr.reminder_id, rr.user_id
FROM reminder_recipients rr
JOIN reminders r ON r.id = rr.reminder_id
JOIN workspace_members m ON m.workspace_id = r.workspace_id AND m.user_id = rr.user_id
WHERE rr.reminder_id = ANY (sqlc.arg(reminder_ids)::uuid[])
ORDER BY rr.reminder_id, m.created_at, rr.user_id;

-- name: CreateOccurrence :one
-- The partial unique index allows at most one active occurrence per reminder,
-- so a second insert while one is active fails at the database level.
INSERT INTO reminder_occurrences (
    reminder_id,
    scheduled_at,
    status
) VALUES (
    $1, $2, 'active'
)
RETURNING *;

-- name: CreateFiredOccurrence :one
-- The scheduler creates the row of a first firing in the transaction that
-- queues its messages. The id is generated before, because the «✅ Выполнено»
-- button carries it in its payload.
INSERT INTO reminder_occurrences (
    id,
    reminder_id,
    scheduled_at,
    first_sent_at,
    repeat_count,
    next_repeat_at,
    status,
    deliveries
) VALUES (
    $1, $2, $3, $4, 1, $5, 'active', $6
)
RETURNING *;

-- name: RecordOccurrenceRepeat :one
-- One repeat of an active occurrence: the counter grows when an earlier message
-- arrived, and the next repeat moves. The delivery refs change when the new
-- message arrives. Only an active occurrence is touched, so a confirmation that
-- won the race is never overwritten.
UPDATE reminder_occurrences
SET repeat_count   = repeat_count + sqlc.arg(increment)::int,
    next_repeat_at = sqlc.arg(next_repeat_at),
    updated_at     = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND status = 'active'
RETURNING *;

-- name: GetOccurrence :one
-- One occurrence of one reminder. Callers classify the status themselves: a
-- confirmation answers differently for completed, cancelled and unknown rows.
SELECT * FROM reminder_occurrences
WHERE id = $1
  AND reminder_id = $2;

-- name: GetOccurrenceStatus :one
SELECT status FROM reminder_occurrences
WHERE id = $1;

-- name: LockOccurrence :one
-- The delivery of a message and the confirmation of its occurrence exclude each
-- other.
SELECT * FROM reminder_occurrences
WHERE id = $1
FOR UPDATE;

-- name: SetOccurrenceDeliveries :exec
UPDATE reminder_occurrences
SET deliveries = $2
WHERE id = $1;

-- name: SetReminderLastError :exec
-- updated_at stays: it guards the rule, and the rule did not change.
UPDATE reminders
SET last_error = sqlc.narg(last_error)
WHERE id = (SELECT o.reminder_id FROM reminder_occurrences o WHERE o.id = sqlc.arg(occurrence_id));

-- name: GetActiveOccurrence :one
SELECT * FROM reminder_occurrences
WHERE reminder_id = $1
  AND status = 'active';

-- name: ListActiveOccurrencesByUser :many
-- One query for the whole list answer: the active occurrence of every reminder
-- of the user.
SELECT o.* FROM reminder_occurrences o
JOIN reminders r ON r.id = o.reminder_id
JOIN workspace_members m ON m.workspace_id = r.workspace_id AND m.user_id = $1
WHERE o.status = 'active';

-- name: CancelActiveOccurrence :execrows
-- Editing or disabling a reminder drops its pending firing: the user asked for
-- something else, so the old message must not be repeated.
UPDATE reminder_occurrences
SET status         = 'cancelled',
    next_repeat_at = NULL,
    updated_at     = now()
WHERE reminder_id = $1
  AND status = 'active';

-- name: CompleteOccurrence :one
-- Confirms one specific occurrence of a reminder. The WHERE clause is the
-- guard: only an active occurrence changes, and the membership check is part of
-- the same statement, so the chat button, the HTTP API and MCP have exactly one
-- winner and one answer.
UPDATE reminder_occurrences o
SET status         = 'completed',
    completed_at   = sqlc.arg(completed_at)::timestamptz,
    next_repeat_at = NULL,
    updated_at     = sqlc.arg(completed_at)::timestamptz
FROM reminders r
WHERE o.id = sqlc.arg(occurrence_id)::uuid
  AND o.reminder_id = r.id
  AND r.id = sqlc.arg(reminder_id)::uuid
  AND EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      )
  AND o.status = 'active'
RETURNING o.*;

-- name: CanAccessReminder :one
-- Deliberately returns a row for a foreign reminder too: a confirmation has to
-- tell "not your reminder" from "gone". The id comes from a button of that chat
-- and is not enumerable.
SELECT EXISTS (
        SELECT 1 FROM workspace_members m
        WHERE m.workspace_id = r.workspace_id
          AND m.user_id = sqlc.arg(user_id)::uuid
      ) AS allowed
FROM reminders r
WHERE r.id = sqlc.arg(id)::uuid;

-- name: ClaimDueReminders :many
-- Claims a batch of due work for one scheduler tick. The rows stay locked for
-- the rest of the short transaction, so two replicas never claim the same
-- reminder: SKIP LOCKED sends the second one to the next reminder instead of
-- making it wait. lock_until is the lease that protects the row while the
-- message travels through the messenger.
WITH due AS (
    SELECT r.id
    FROM reminders r
    WHERE r.enabled
      AND (r.lock_until IS NULL OR r.lock_until < sqlc.arg(now)::timestamptz)
      AND (
            (
                r.next_due_at IS NOT NULL
                AND r.next_due_at <= sqlc.arg(now)::timestamptz
                AND NOT EXISTS (
                    SELECT 1 FROM reminder_occurrences o
                    WHERE o.reminder_id = r.id
                      AND o.status = 'active'
                )
            )
            OR EXISTS (
                SELECT 1 FROM reminder_occurrences o
                WHERE o.reminder_id = r.id
                  AND o.status = 'active'
                  AND o.next_repeat_at IS NOT NULL
                  AND o.next_repeat_at <= sqlc.arg(now)::timestamptz
            )
      )
    ORDER BY r.next_due_at NULLS LAST, r.id
    LIMIT sqlc.arg(batch_size)::int
    FOR UPDATE SKIP LOCKED
)
UPDATE reminders r
SET lock_until = sqlc.arg(lock_until)::timestamptz
FROM due
WHERE r.id = due.id
RETURNING r.*;

-- name: FinishReminderFirstFire :one
-- Persists a successful first firing: the next due time moves from "now" (NULL
-- when the recurrence has no future occurrence), the fired counter grows, the
-- delivery error is gone and the lease is released. updated_at is part of the
-- guard, so a rule the user changed while the message was in flight is never
-- overwritten by the stale worker.
UPDATE reminders
SET next_due_at       = sqlc.arg(next_due_at),
    occurrences_fired = occurrences_fired + 1,
    last_error        = NULL,
    lock_until        = NULL,
    updated_at        = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(reminder_id)::uuid
  AND lock_until = sqlc.arg(lock_until)::timestamptz
  AND updated_at = sqlc.arg(unchanged_since)::timestamptz
RETURNING *;

-- name: FinishReminderRepeat :one
-- Releases the lease after a successful repeat. The schedule does not change:
-- next_due_at already points at the following firing of the rule.
UPDATE reminders
SET last_error = NULL,
    lock_until = NULL,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(reminder_id)::uuid
  AND lock_until = sqlc.arg(lock_until)::timestamptz
RETURNING *;

-- name: FinishReminder :one
-- Closes a rule whose recurrence has no future occurrence: the last occurrence
-- was confirmed and the reminder must never fire again. It stays visible as
-- «завершено», so only `enabled` and `next_due_at` change, not the rule itself.
UPDATE reminders
SET enabled     = false,
    next_due_at = NULL,
    finished_at = sqlc.arg(finished_at)::timestamptz,
    updated_at  = sqlc.arg(finished_at)::timestamptz
WHERE id = sqlc.arg(reminder_id)::uuid
RETURNING *;

-- name: ReleaseReminderLease :execrows
-- Gives the lease back after a failed delivery without changing any state: the
-- next tick retries the same firing, so a messenger outage delays a reminder
-- instead of losing it.
UPDATE reminders
SET last_error = sqlc.arg(last_error),
    lock_until = NULL,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(reminder_id)::uuid
  AND lock_until = sqlc.arg(lock_until)::timestamptz;
