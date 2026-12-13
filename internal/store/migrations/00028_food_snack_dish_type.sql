-- +goose Up
-- Appetizers and sandwiches get their own dish type instead of "other".
ALTER TABLE food_recipes DROP CONSTRAINT food_recipes_dish_type_check;
ALTER TABLE food_recipes ADD CONSTRAINT food_recipes_dish_type_check CHECK (dish_type IN
    ('soup', 'stew', 'main', 'side', 'salad', 'porridge', 'breakfast', 'bake', 'dessert', 'drink', 'snack', 'other'));

-- +goose Down
UPDATE food_recipes SET dish_type = 'other' WHERE dish_type = 'snack';
ALTER TABLE food_recipes DROP CONSTRAINT food_recipes_dish_type_check;
ALTER TABLE food_recipes ADD CONSTRAINT food_recipes_dish_type_check CHECK (dish_type IN
    ('soup', 'stew', 'main', 'side', 'salad', 'porridge', 'breakfast', 'bake', 'dessert', 'drink', 'other'));
