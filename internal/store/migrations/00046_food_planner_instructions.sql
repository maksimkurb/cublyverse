-- +goose Up
-- Free-text wishes of the household for the AI planner.
ALTER TABLE food_prefs
    ADD COLUMN planner_instructions text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE food_prefs DROP COLUMN planner_instructions;
