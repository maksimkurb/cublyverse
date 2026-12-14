-- +goose Up
-- +goose StatementBegin
-- «Покушать»: breakfast gets its own cooking-time limit (default 20 minutes),
-- separate from the weekday/weekend limits. Recipes with unknown cooking
-- time are never suggested for breakfast (enforced by the planner).
ALTER TABLE food_prefs
    ADD COLUMN breakfast_max_min integer NOT NULL DEFAULT 20,
    ADD CONSTRAINT food_prefs_breakfast_max_min_check CHECK (breakfast_max_min > 0);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_prefs DROP COLUMN breakfast_max_min;
-- +goose StatementEnd
