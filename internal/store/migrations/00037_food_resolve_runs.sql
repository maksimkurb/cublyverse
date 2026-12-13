-- +goose Up
-- +goose StatementBegin
-- «Покушать»: daily budget of the LLM dictionary resolver (F2-10,
-- docs/food/DESIGN.md §3 "Разбор ингредиентов"). One row per calendar day
-- counts how many unmatched names were sent to the model, so the daily job
-- and the on-demand `food ingredients resolve` together never exceed 200
-- names a day. The counter is written in the same transaction as the
-- resolutions.
CREATE TABLE food_resolve_runs (
    day   date    PRIMARY KEY,
    names integer NOT NULL DEFAULT 0,
    CONSTRAINT food_resolve_runs_names_check CHECK (names >= 0)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_resolve_runs;
-- +goose StatementEnd
