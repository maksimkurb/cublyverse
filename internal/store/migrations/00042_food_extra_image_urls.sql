-- +goose Up
-- +goose StatementBegin
-- «Покушать»: article photos that belong to no kept step (the photo of a
-- dropped farewell step and trailing dataset photos) are stored on the
-- recipe so the card can show them after the steps (DESIGN §3). Hand-written
-- recipes keep the empty default.
ALTER TABLE food_recipes ADD COLUMN extra_image_urls text[] NOT NULL DEFAULT '{}';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_recipes DROP COLUMN extra_image_urls;
-- +goose StatementEnd
