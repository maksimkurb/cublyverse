-- name: GetHealthProfile :one
SELECT * FROM health_profiles
WHERE user_id = $1;

-- name: UpsertHealthProfile :one
INSERT INTO health_profiles (user_id, birth_date, height_cm, high_risk)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE
SET birth_date = EXCLUDED.birth_date,
    height_cm  = EXCLUDED.height_cm,
    high_risk  = EXCLUDED.high_risk,
    updated_at = now()
RETURNING *;

-- name: CreateHealthReading :one
-- No row comes back when the client id is already used.
INSERT INTO health_readings (
    user_id, client_id, kind, measured_at, systolic, diastolic, pulse,
    glucose, glucose_when, weight_kg, note
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (user_id, client_id) DO NOTHING
RETURNING *;

-- name: GetHealthReadingByClientID :one
SELECT * FROM health_readings
WHERE user_id = $1 AND client_id = $2;

-- name: GetHealthReading :one
SELECT * FROM health_readings
WHERE id = $1 AND user_id = $2
FOR UPDATE;

-- name: UpdateHealthReading :one
UPDATE health_readings
SET measured_at  = $3,
    systolic     = $4,
    diastolic    = $5,
    pulse        = $6,
    glucose      = $7,
    glucose_when = $8,
    weight_kg    = $9,
    note         = $10
WHERE id = $1 AND user_id = $2
RETURNING *;

-- name: DeleteHealthReading :execrows
DELETE FROM health_readings
WHERE id = $1 AND user_id = $2;

-- name: PageHealthReadings :many
-- Newest first; the cursor is the position of the last row of the page before.
SELECT * FROM health_readings
WHERE user_id = sqlc.arg(user_id)
  AND (sqlc.narg(kind)::text IS NULL OR kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR measured_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR measured_at < sqlc.narg(to_at)::timestamptz)
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL
       OR (measured_at, id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY measured_at DESC, id DESC
LIMIT sqlc.arg(page_size)::int;

-- name: ListHealthReadings :many
-- One kind over a period, oldest first: charts, summaries and the export.
SELECT * FROM health_readings
WHERE user_id = sqlc.arg(user_id)
  AND kind = sqlc.arg(kind)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR measured_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR measured_at < sqlc.narg(to_at)::timestamptz)
ORDER BY measured_at, id;

-- name: GetHealthBounds :many
-- First and last reading of a kind; no row when there are none.
SELECT kind, min(measured_at)::timestamptz AS first_at, max(measured_at)::timestamptz AS last_at
FROM health_readings
WHERE user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind)
  AND (NOT sqlc.arg(with_pulse)::boolean OR pulse IS NOT NULL)
GROUP BY kind;

-- name: ListHealthDiaries :many
-- The caller's own diary and those opened to them, the own one first.
SELECT u.id, u.email, u.display_name
FROM users u
WHERE u.id = sqlc.arg(user_id)::uuid
   OR EXISTS (SELECT 1 FROM health_shares s WHERE s.owner_id = u.id AND s.viewer_id = sqlc.arg(user_id)::uuid)
ORDER BY u.id <> sqlc.arg(user_id)::uuid, u.display_name NULLS LAST, u.id;

-- name: CanReadHealthDiary :one
SELECT EXISTS (
    SELECT 1 FROM health_shares
    WHERE owner_id = $1 AND viewer_id = $2
);

-- name: ListHealthViewers :many
SELECT u.id, u.email, u.display_name
FROM health_shares s
JOIN users u ON u.id = s.viewer_id
WHERE s.owner_id = $1
ORDER BY u.display_name NULLS LAST, u.id;

-- name: KeepHealthViewers :exec
DELETE FROM health_shares
WHERE owner_id = sqlc.arg(owner_id)
  AND NOT viewer_id = ANY (sqlc.arg(viewer_ids)::uuid[]);

-- name: AddHealthViewer :execrows
INSERT INTO health_shares (owner_id, viewer_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: LeaveHealthDiary :execrows
DELETE FROM health_shares
WHERE owner_id = $1 AND viewer_id = $2;
