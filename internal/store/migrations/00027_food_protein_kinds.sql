-- +goose Up
-- Turkey, duck, goose, rabbit and game are separate meats, not chicken or "none".
ALTER TABLE food_ingredients DROP CONSTRAINT food_ingredients_protein_kind_check;
ALTER TABLE food_ingredients ADD CONSTRAINT food_ingredients_protein_kind_check
    CHECK (protein_kind IN ('chicken', 'turkey', 'duck', 'goose', 'beef', 'pork', 'lamb',
                            'rabbit', 'game', 'fish', 'legume', 'dairy', 'egg', 'none'));
ALTER TABLE food_recipes DROP CONSTRAINT food_recipes_protein_kind_check;
ALTER TABLE food_recipes ADD CONSTRAINT food_recipes_protein_kind_check
    CHECK (protein_kind IN ('chicken', 'turkey', 'duck', 'goose', 'beef', 'pork', 'lamb',
                            'rabbit', 'game', 'fish', 'legume', 'dairy', 'egg', 'none'));

-- +goose Down
UPDATE food_ingredients SET protein_kind = 'chicken' WHERE protein_kind IN ('turkey', 'duck', 'goose');
UPDATE food_ingredients SET protein_kind = 'none' WHERE protein_kind IN ('rabbit', 'game');
UPDATE food_recipes SET protein_kind = 'chicken' WHERE protein_kind IN ('turkey', 'duck', 'goose');
UPDATE food_recipes SET protein_kind = 'none' WHERE protein_kind IN ('rabbit', 'game');
ALTER TABLE food_ingredients DROP CONSTRAINT food_ingredients_protein_kind_check;
ALTER TABLE food_ingredients ADD CONSTRAINT food_ingredients_protein_kind_check
    CHECK (protein_kind IN ('chicken', 'beef', 'pork', 'lamb', 'fish', 'legume', 'dairy', 'egg', 'none'));
ALTER TABLE food_recipes DROP CONSTRAINT food_recipes_protein_kind_check;
ALTER TABLE food_recipes ADD CONSTRAINT food_recipes_protein_kind_check
    CHECK (protein_kind IN ('chicken', 'beef', 'pork', 'lamb', 'fish', 'legume', 'dairy', 'egg', 'none'));
