-- +goose Up
-- +goose StatementBegin
-- «Покушать»: daily fiber goal of the space (DESIGN §4). NULL means no goal:
-- the planner applies no fiber bonus and no breakfast flour penalty. The
-- per-run balance override (balance=fiber) falls back to 30 g/day when this
-- pref is unset (FiberRunGoalG in the food package).
ALTER TABLE food_prefs
    ADD COLUMN fiber_goal_g integer
    CONSTRAINT food_prefs_fiber_goal_g_check CHECK (fiber_goal_g IS NULL OR fiber_goal_g > 0);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_prefs DROP COLUMN fiber_goal_g;
-- +goose StatementEnd
