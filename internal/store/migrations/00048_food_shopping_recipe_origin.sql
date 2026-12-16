-- +goose Up
-- +goose StatementBegin
-- «Добавить всё для рецептов» materializes recipe needs as explicit shopping
-- lines: the origin "recipe" marks those lines apart from hand-added ones
-- (docs/food/DESIGN.md §5).
ALTER TABLE food_shopping_manual
    DROP CONSTRAINT food_shopping_manual_origin_check;
ALTER TABLE food_shopping_manual
    ADD CONSTRAINT food_shopping_manual_origin_check
    CHECK (origin IN ('manual', 'voice', 'agent', 'recipe'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
UPDATE food_shopping_manual SET origin = 'agent' WHERE origin = 'recipe';
ALTER TABLE food_shopping_manual
    DROP CONSTRAINT food_shopping_manual_origin_check;
ALTER TABLE food_shopping_manual
    ADD CONSTRAINT food_shopping_manual_origin_check
    CHECK (origin IN ('manual', 'voice', 'agent'));
-- +goose StatementEnd
