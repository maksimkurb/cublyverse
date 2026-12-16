-- +goose Up
-- Ready-made swap options of a plan slot (DESIGN §4): recipe ids of the
-- alternatives offered for the standing dish. Empty until the planner (or
-- the lazy backfill on read) fills them; the replaced dish becomes the
-- first option on a swap, so swapping back is one tap.
ALTER TABLE food_plan_entries
    ADD COLUMN alternatives jsonb NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE food_plan_entries DROP COLUMN alternatives;
