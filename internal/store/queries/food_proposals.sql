-- Proposals of the food module (docs/food/DESIGN.md §7, story F9-2):
-- agent suggestions that a person confirms.

-- name: CreateFoodProposal :one
INSERT INTO food_proposals (workspace_id, user_id, source, screen, transcript, explanation, ops, memories, status, personal_status, apply_until, purge_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- name: GetFoodProposal :one
SELECT * FROM food_proposals
WHERE id = $1
  AND workspace_id = $2;

-- name: GetFoodProposalByID :one
-- Proposal lookup for bot presses: the button payload carries only the
-- proposal id, the space and the author come from the row (DESIGN §8).
SELECT * FROM food_proposals
WHERE id = $1;

-- name: LockFoodProposal :one
SELECT * FROM food_proposals
WHERE id = $1
  AND workspace_id = $2
FOR UPDATE;

-- name: ListFoodPendingProposals :many
SELECT * FROM food_proposals
WHERE workspace_id = $1
  AND status = 'pending'
ORDER BY created_at, id;

-- name: CountFoodPendingByAuthor :one
SELECT count(*) FROM food_proposals
WHERE workspace_id = $1
  AND user_id = $2
  AND status = 'pending';

-- name: UpdateFoodProposalAfterApply :one
UPDATE food_proposals
SET status = $3,
    personal_status = $4,
    error = $5,
    updated_at = now()
WHERE id = $1
  AND workspace_id = $2
RETURNING *;

-- name: SetFoodProposalError :exec
UPDATE food_proposals
SET error = $3,
    updated_at = now()
WHERE id = $1
  AND workspace_id = $2;

-- name: ExpireFoodProposals :execrows
UPDATE food_proposals
SET status = 'expired',
    updated_at = now()
WHERE status = 'pending'
  AND apply_until <= $1;

-- name: DropExpiredFoodPersonal :execrows
UPDATE food_proposals
SET personal_status = 'dropped',
    updated_at = now()
WHERE personal_status = 'pending'
  AND apply_until <= $1;

-- name: PurgeFoodTranscripts :execrows
UPDATE food_proposals
SET transcript = NULL,
    updated_at = now()
WHERE transcript IS NOT NULL
  AND purge_at <= $1;

-- name: DropOrphanFoodPersonal :execrows
-- Personal part of proposals whose author left the space: nobody can confirm it.
UPDATE food_proposals p
SET personal_status = 'dropped',
    updated_at = now()
WHERE p.personal_status = 'pending'
  AND NOT EXISTS (
    SELECT 1 FROM workspace_members m
    WHERE m.workspace_id = p.workspace_id
      AND m.user_id = p.user_id
  );

-- name: SetFoodProposalContent :exec
-- The voice card was edited before the answer: the proposal becomes what the
-- person accepted, under the same id.
UPDATE food_proposals
SET ops = $3,
    memories = $4
WHERE id = $1
  AND workspace_id = $2;
