-- +goose Up
-- +goose StatementBegin
-- «Покушать»: sharing the «Купить» list with the space (WebApp rework,
-- item 12) reuses food_rate_events for the one-per-minute tap guard, so the
-- kind check gains 'share'. The «Дома»/«Купить» add forms (item 13) get
-- server-side quick amounts: suggest_qty/suggest_unit pin the preselected
-- chip of common products (milk 1 l, butter 1 pack, ...); NULL means the
-- derivation from unit weights and density applies, or no suggestion at all
-- (spices).
ALTER TABLE food_rate_events DROP CONSTRAINT food_rate_events_kind_check;
ALTER TABLE food_rate_events ADD CONSTRAINT food_rate_events_kind_check CHECK (kind IN ('voice', 'import', 'share'));
ALTER TABLE food_ingredients ADD COLUMN suggest_qty double precision NULL;
ALTER TABLE food_ingredients ADD COLUMN suggest_unit text NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE food_ingredients DROP COLUMN suggest_unit;
ALTER TABLE food_ingredients DROP COLUMN suggest_qty;
ALTER TABLE food_rate_events DROP CONSTRAINT food_rate_events_kind_check;
ALTER TABLE food_rate_events ADD CONSTRAINT food_rate_events_kind_check CHECK (kind IN ('voice', 'import'));
-- +goose StatementEnd
