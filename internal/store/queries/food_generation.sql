-- name: CreateFoodGenerationJob :one
-- Starts a generation job. Zero rows (ON CONFLICT DO NOTHING) means a job is
-- already running for this workspace and week: the caller reads that one
-- (partial unique index on running jobs), so a second POST is idempotent.
INSERT INTO food_generation_jobs (workspace_id, user_id, week, mode, stage, progress)
VALUES ($1, $2, $3, $4, 'Загружаем блюда…', 0.05)
ON CONFLICT (workspace_id, week) WHERE status = 'running' DO NOTHING
RETURNING *;

-- name: GetRunningFoodGenerationJob :one
SELECT * FROM food_generation_jobs
WHERE workspace_id = $1 AND week = $2 AND status = 'running'
ORDER BY created_at DESC
LIMIT 1;

-- name: GetFoodGenerationJob :one
SELECT * FROM food_generation_jobs
WHERE workspace_id = $1 AND id = $2;

-- name: GetLatestFoodGenerationJob :one
SELECT * FROM food_generation_jobs
WHERE workspace_id = $1 AND week = $2
ORDER BY created_at DESC
LIMIT 1;

-- name: UpdateFoodGenerationJobProgress :execrows
UPDATE food_generation_jobs
SET stage = $3, progress = $4, updated_at = now()
WHERE workspace_id = $1 AND id = $2 AND status = 'running';

-- name: FinishFoodGenerationJob :execrows
UPDATE food_generation_jobs
SET status = 'done', stage = '', progress = 1,
    agent_used = $3, agent_rounds = $4, error = NULL, updated_at = now()
WHERE workspace_id = $1 AND id = $2 AND status = 'running';

-- name: FailFoodGenerationJob :execrows
UPDATE food_generation_jobs
SET status = 'error', stage = '', error = $3, updated_at = now()
WHERE workspace_id = $1 AND id = $2 AND status = 'running';

-- name: FailStaleFoodGenerationJobs :execrows
-- A running job nobody updated for a long time lost its worker (crash or
-- restart): reading marks it error instead of polling forever. The cutoff
-- uses the database clock ($2 = stale seconds) so a pinned service clock
-- can never mark a fresh job stale.
UPDATE food_generation_jobs
SET status = 'error', stage = '', error = sqlc.arg(error), updated_at = now()
WHERE workspace_id = sqlc.arg(workspace_id) AND status = 'running' AND updated_at < now() - (sqlc.arg(stale_seconds)::bigint * interval '1 second');
