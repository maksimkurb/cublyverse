-- +goose Up
-- +goose StatementBegin
-- «Покушать»: optional Hermes-assisted week planning (DESIGN §4, §10). Off by
-- default; when on, generation asks the configured agent to distribute dishes
-- from Go-built candidate batches and Go validates everything (agentplan.go).
ALTER TABLE food_prefs
    ADD COLUMN agent_planner boolean NOT NULL DEFAULT false;

-- Asynchronous week generation with real progress. One running job per
-- workspace+week: a second POST while running returns the running job.
CREATE TABLE food_generation_jobs (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    week          date NOT NULL,
    mode          text NOT NULL CHECK (mode IN ('empty', 'all')),
    status        text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'error')),
    stage         text NOT NULL DEFAULT '',
    progress      double precision NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 1),
    error         text,
    agent_used    boolean NOT NULL DEFAULT false,
    agent_rounds  integer NOT NULL DEFAULT 0 CHECK (agent_rounds >= 0),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX food_generation_jobs_running_uq
    ON food_generation_jobs (workspace_id, week)
    WHERE status = 'running';
CREATE INDEX food_generation_jobs_week_idx
    ON food_generation_jobs (workspace_id, week, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_generation_jobs;
ALTER TABLE food_prefs DROP COLUMN agent_planner;
-- +goose StatementEnd
