-- +goose Up
-- +goose StatementBegin
-- One workspace-wide «Купить» list instead of a separate list per week
-- (docs/food/DESIGN.md §5). Existing data from every week is merged, never
-- dropped: explicit lines keep their rows (the same product sums on read),
-- the latest edit wins per product, and a purchase's «Дома» links follow the
-- purchase kept for its product.
ALTER TABLE food_shopping_manual DROP CONSTRAINT IF EXISTS food_shopping_manual_week_check;
DROP INDEX IF EXISTS food_shopping_manual_week_idx;
ALTER TABLE food_shopping_manual DROP COLUMN week;

ALTER TABLE food_shopping_overrides DROP CONSTRAINT IF EXISTS food_shopping_overrides_pkey;
DELETE FROM food_shopping_overrides AS old
USING food_shopping_overrides AS newer
WHERE old.workspace_id = newer.workspace_id
  AND old.product_key = newer.product_key
  AND (newer.updated_at > old.updated_at OR (newer.updated_at = old.updated_at AND newer.week > old.week));
ALTER TABLE food_shopping_overrides DROP CONSTRAINT IF EXISTS food_shopping_overrides_week_check;
ALTER TABLE food_shopping_overrides DROP COLUMN week;
ALTER TABLE food_shopping_overrides ADD CONSTRAINT food_shopping_overrides_pkey PRIMARY KEY (workspace_id, product_key);

WITH keep AS (
    SELECT id,
           first_value(id) OVER (
               PARTITION BY workspace_id, product_key
               ORDER BY bought_at DESC, id DESC
           ) AS keep_id
    FROM food_purchases
)
UPDATE food_pantry_items AS item
SET purchase_id = keep.keep_id
FROM keep
WHERE item.purchase_id = keep.id
  AND keep.id <> keep.keep_id;

WITH keep AS (
    SELECT id,
           first_value(id) OVER (
               PARTITION BY workspace_id, product_key
               ORDER BY bought_at DESC, id DESC
           ) AS keep_id
    FROM food_purchases
)
DELETE FROM food_purchases AS purchase
USING keep
WHERE purchase.id = keep.id
  AND keep.id <> keep.keep_id;

ALTER TABLE food_purchases DROP CONSTRAINT IF EXISTS food_purchases_key;
ALTER TABLE food_purchases DROP CONSTRAINT IF EXISTS food_purchases_week_check;
ALTER TABLE food_purchases DROP COLUMN week;
ALTER TABLE food_purchases ADD CONSTRAINT food_purchases_key UNIQUE (workspace_id, product_key);

ALTER TABLE food_shopping_widgets DROP CONSTRAINT IF EXISTS food_shopping_widgets_week_monday;
DROP INDEX IF EXISTS food_shopping_widgets_workspace_week_idx;
ALTER TABLE food_shopping_widgets DROP COLUMN week;
CREATE INDEX food_shopping_widgets_workspace_created_idx ON food_shopping_widgets (workspace_id, created_at);

ALTER TABLE food_shopping_live_messages DROP CONSTRAINT IF EXISTS food_shopping_live_messages_week_monday;
ALTER TABLE food_shopping_live_messages DROP COLUMN week;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- Restore the per-week shape; rows get the Monday of their creation/update
-- timestamp because the original week is not kept after the merge.
ALTER TABLE food_shopping_live_messages ADD COLUMN week date;
UPDATE food_shopping_live_messages
SET week = date_trunc('week', created_at)::date;
ALTER TABLE food_shopping_live_messages ALTER COLUMN week SET NOT NULL;
ALTER TABLE food_shopping_live_messages
    ADD CONSTRAINT food_shopping_live_messages_week_monday CHECK (extract(isodow FROM week) = 1);

ALTER TABLE food_shopping_widgets ADD COLUMN week date;
UPDATE food_shopping_widgets
SET week = date_trunc('week', created_at)::date;
ALTER TABLE food_shopping_widgets ALTER COLUMN week SET NOT NULL;
ALTER TABLE food_shopping_widgets
    ADD CONSTRAINT food_shopping_widgets_week_monday CHECK (extract(isodow FROM week) = 1);
DROP INDEX IF EXISTS food_shopping_widgets_workspace_created_idx;
CREATE INDEX food_shopping_widgets_workspace_week_idx ON food_shopping_widgets (workspace_id, week);

ALTER TABLE food_purchases DROP CONSTRAINT IF EXISTS food_purchases_key;
ALTER TABLE food_purchases ADD COLUMN week date;
UPDATE food_purchases
SET week = date_trunc('week', bought_at)::date;
ALTER TABLE food_purchases ALTER COLUMN week SET NOT NULL;
ALTER TABLE food_purchases
    ADD CONSTRAINT food_purchases_week_check CHECK (extract(isodow FROM week) = 1);
ALTER TABLE food_purchases
    ADD CONSTRAINT food_purchases_key UNIQUE (workspace_id, week, product_key);

ALTER TABLE food_shopping_overrides DROP CONSTRAINT IF EXISTS food_shopping_overrides_pkey;
ALTER TABLE food_shopping_overrides ADD COLUMN week date;
UPDATE food_shopping_overrides
SET week = date_trunc('week', updated_at)::date;
ALTER TABLE food_shopping_overrides ALTER COLUMN week SET NOT NULL;
ALTER TABLE food_shopping_overrides
    ADD CONSTRAINT food_shopping_overrides_week_check CHECK (extract(isodow FROM week) = 1);
ALTER TABLE food_shopping_overrides
    ADD CONSTRAINT food_shopping_overrides_pkey PRIMARY KEY (workspace_id, week, product_key);

ALTER TABLE food_shopping_manual ADD COLUMN week date;
UPDATE food_shopping_manual
SET week = date_trunc('week', created_at)::date;
ALTER TABLE food_shopping_manual ALTER COLUMN week SET NOT NULL;
ALTER TABLE food_shopping_manual
    ADD CONSTRAINT food_shopping_manual_week_check CHECK (extract(isodow FROM week) = 1);
CREATE INDEX food_shopping_manual_week_idx ON food_shopping_manual (workspace_id, week);
-- +goose StatementEnd
