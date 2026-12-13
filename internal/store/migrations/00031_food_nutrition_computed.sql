-- +goose Up
-- +goose StatementBegin
-- «Покушать»: the features stage (F2-5) fills kcal, protein, fat and carbs from
-- the ingredients when the source has none. The flag tells those values from
-- the source's own, so a recompute replaces the first and never touches the
-- second (docs/food/DESIGN.md §3, «Клетчатка и ярлыки»).
ALTER TABLE food_recipes ADD COLUMN nutrition_computed boolean NOT NULL DEFAULT false;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- The computed values are not the source's: they are dropped with the flag.
UPDATE food_recipes SET kcal = NULL, protein = NULL, fat = NULL, carbs = NULL WHERE nutrition_computed;
ALTER TABLE food_recipes DROP COLUMN nutrition_computed;
-- +goose StatementEnd
