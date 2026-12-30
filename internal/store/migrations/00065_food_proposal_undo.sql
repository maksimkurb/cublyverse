-- +goose Up
-- +goose StatementBegin
-- Undo of an applied proposal (docs/food/DESIGN.md §7): `undo` holds what the
-- apply changed, row by row, `undo_result` what an undo put back and what it
-- left alone because somebody changed it since. Proposals applied before this
-- migration have no `undo` data and cannot be undone.
ALTER TABLE food_proposals
    ADD COLUMN undo        jsonb NULL,
    ADD COLUMN undo_result jsonb NULL;
ALTER TABLE food_proposals DROP CONSTRAINT food_proposals_status_check;
ALTER TABLE food_proposals ADD CONSTRAINT food_proposals_status_check
    CHECK (status IN ('pending', 'applied', 'rejected', 'expired', 'undone'));
ALTER TABLE food_proposals DROP CONSTRAINT food_proposals_personal_status_check;
ALTER TABLE food_proposals ADD CONSTRAINT food_proposals_personal_status_check
    CHECK (personal_status IN ('none', 'pending', 'applied', 'dropped', 'undone'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
UPDATE food_proposals SET status = 'applied' WHERE status = 'undone';
UPDATE food_proposals SET personal_status = 'dropped' WHERE personal_status = 'undone';
ALTER TABLE food_proposals DROP CONSTRAINT food_proposals_status_check;
ALTER TABLE food_proposals ADD CONSTRAINT food_proposals_status_check
    CHECK (status IN ('pending', 'applied', 'rejected', 'expired'));
ALTER TABLE food_proposals DROP CONSTRAINT food_proposals_personal_status_check;
ALTER TABLE food_proposals ADD CONSTRAINT food_proposals_personal_status_check
    CHECK (personal_status IN ('none', 'pending', 'applied', 'dropped'));
ALTER TABLE food_proposals
    DROP COLUMN undo_result,
    DROP COLUMN undo;
-- +goose StatementEnd
