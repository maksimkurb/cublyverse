-- +goose Up
-- +goose StatementBegin
-- «Покушать»: «ужин доедаем на следующий обед». When on, a dinner the family
-- cooks leaves one portion of leftovers for the next day's lunch (same week),
-- both when the week is generated and when a dinner is placed by hand.
ALTER TABLE food_prefs
    ADD COLUMN dinner_to_lunch boolean NOT NULL DEFAULT false;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_prefs DROP COLUMN dinner_to_lunch;
-- +goose StatementEnd
