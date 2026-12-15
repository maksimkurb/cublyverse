-- +goose Up
-- +goose StatementBegin
-- Photos of imported recipes move to the S3 bucket: a row keeps the object
-- key and no bytes. Rows written before keep their bytes until the startup
-- mover uploads them (it clears data once the object is stored).
ALTER TABLE food_recipe_photos ALTER COLUMN data DROP NOT NULL;
ALTER TABLE food_recipe_photos ADD COLUMN object_key text;
ALTER TABLE food_recipe_photos ADD CONSTRAINT food_recipe_photos_body_check
    CHECK (data IS NOT NULL OR object_key IS NOT NULL);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM food_recipe_photos WHERE data IS NULL;
ALTER TABLE food_recipe_photos DROP CONSTRAINT food_recipe_photos_body_check;
ALTER TABLE food_recipe_photos DROP COLUMN object_key;
ALTER TABLE food_recipe_photos ALTER COLUMN data SET NOT NULL;
-- +goose StatementEnd
