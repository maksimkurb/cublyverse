-- +goose Up
-- +goose StatementBegin
-- «Покушать»: weight of one unit for an ingredient where the unit has no
-- weight of its own (щепотка, пучок, банка, пачка, ...), as an object
-- {"unit code": grams}, e.g. {"can": 185, "pinch": 0.4}. The ingredient stage
-- reads it before the per-unit defaults of the units package
-- (docs/food/DESIGN.md §2, §13).
ALTER TABLE food_ingredients ADD COLUMN unit_grams jsonb NOT NULL DEFAULT '{}';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_ingredients DROP COLUMN unit_grams;
-- +goose StatementEnd
