-- +goose Up
-- +goose StatementBegin
-- «Покушать»: the data of one food space (docs/food/DESIGN.md §2). Every table
-- hangs on workspaces(id) ON DELETE CASCADE. Personal rows (preferences,
-- feedback, rate events) go with the user; authorship columns of shared rows
-- are SET NULL, so removing a user never wipes the family's plan. A plan entry
-- outlives its recipe through title_snapshot.
--
-- food_presence, food_proposals and food_notifications_sent arrive with the
-- stories that use them (F7-1, F9-2, F12-1).

-- Shared settings. A missing row reads as the defaults of DESIGN §2; NULL in
-- servings, cuisines_prefer and aisle_order also means "derive the default":
-- the member count, the familiar cuisines, the order of food_aisles.sort.
CREATE TABLE food_prefs (
    workspace_id    uuid        PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    timezone        text        NOT NULL DEFAULT 'Europe/Moscow',
    equipment       text[]      NOT NULL DEFAULT '{stove,oven}',
    meals           jsonb       NOT NULL DEFAULT '{"weekday": ["breakfast", "lunch", "dinner"], "weekend": ["breakfast", "lunch", "dinner"]}',
    servings        integer,
    weekday_max_min integer     NOT NULL DEFAULT 45,
    weekend_max_min integer     NOT NULL DEFAULT 90,
    cuisines_prefer text[],
    cuisines_avoid  text[]      NOT NULL DEFAULT '{}',
    aisle_order     text[],
    onboarded_at    timestamptz,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_prefs_servings_check CHECK (servings IS NULL OR servings > 0),
    CONSTRAINT food_prefs_max_min_check CHECK (weekday_max_min > 0 AND weekend_max_min > 0)
);

CREATE TABLE food_member_prefs (
    workspace_id        uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id             uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    allergens           text[]      NOT NULL DEFAULT '{}',
    never_ingredients   uuid[]      NOT NULL DEFAULT '{}',
    dislike_ingredients uuid[]      NOT NULL DEFAULT '{}',
    notes               jsonb       NOT NULL DEFAULT '[]',
    notify              jsonb       NOT NULL DEFAULT '{"weekly": false, "weekly_at": "sun 18:00", "morning": false, "morning_at": "08:00"}',
    onboarded_at        timestamptz,
    updated_at          timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id),
    CONSTRAINT food_member_prefs_allergens_check CHECK (allergens <@ ARRAY[
        'gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soy', 'milk', 'nuts',
        'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs'])
);

-- stars and never_suggest are visible to every member; reason and note only to
-- their author (FR-COLLAB-5).
CREATE TABLE food_recipe_feedback (
    workspace_id  uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    recipe_id     uuid        NOT NULL REFERENCES food_recipes (id) ON DELETE CASCADE,
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    stars         smallint,
    never_suggest boolean     NOT NULL DEFAULT false,
    reason        text,
    note          text,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, recipe_id, user_id),
    CONSTRAINT food_recipe_feedback_stars_check CHECK (stars IS NULL OR stars BETWEEN 1 AND 5)
);
CREATE INDEX food_recipe_feedback_recipe_idx ON food_recipe_feedback (recipe_id);

CREATE TABLE food_favorites (
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    recipe_id    uuid        NOT NULL REFERENCES food_recipes (id) ON DELETE CASCADE,
    added_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    added_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, recipe_id)
);
CREATE INDEX food_favorites_recipe_idx ON food_favorites (recipe_id);

-- One dish per day and meal. The recipe may disappear (a space's own recipe is
-- deleted); the entry then lives on title_snapshot.
CREATE TABLE food_plan_entries (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id   uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    day            date        NOT NULL,
    slot           text        NOT NULL,
    recipe_id      uuid        REFERENCES food_recipes (id) ON DELETE SET NULL,
    title_snapshot text        NOT NULL,
    servings       integer     NOT NULL,
    cook_mode      text        NOT NULL DEFAULT 'cook',
    leftover_of    uuid        REFERENCES food_plan_entries (id) ON DELETE SET NULL,
    status         text        NOT NULL DEFAULT 'planned',
    version        integer     NOT NULL DEFAULT 1,
    updated_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_plan_entries_slot_uniq UNIQUE (workspace_id, day, slot),
    CONSTRAINT food_plan_entries_slot_check CHECK (slot IN ('breakfast', 'lunch', 'dinner', 'snack')),
    CONSTRAINT food_plan_entries_cook_mode_check CHECK (cook_mode IN ('cook', 'leftover')),
    CONSTRAINT food_plan_entries_status_check CHECK (status IN ('planned', 'cooked', 'skipped')),
    CONSTRAINT food_plan_entries_servings_check CHECK (servings > 0)
);
CREATE INDEX food_plan_entries_recipe_idx ON food_plan_entries (recipe_id) WHERE recipe_id IS NOT NULL;
CREATE INDEX food_plan_entries_leftover_idx ON food_plan_entries (leftover_of) WHERE leftover_of IS NOT NULL;

CREATE TABLE food_plan_comments (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    day          date        NOT NULL,
    slot         text,
    user_id      uuid        REFERENCES users (id) ON DELETE SET NULL,
    text         text        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_plan_comments_slot_check CHECK (slot IS NULL OR slot IN ('breakfast', 'lunch', 'dinner', 'snack'))
);
CREATE INDEX food_plan_comments_day_idx ON food_plan_comments (workspace_id, day);

-- «Куплено»: what was bought for a week's list. A purchase can put the product
-- at home (food_pantry_items.purchase_id), and undoing it takes it back out.
-- week is the Monday of the week in the space's time zone.
CREATE TABLE food_purchases (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    week         date        NOT NULL,
    product_key  text        NOT NULL,
    qty          double precision,
    unit         text,
    bought_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    bought_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_purchases_key UNIQUE (workspace_id, week, product_key),
    CONSTRAINT food_purchases_week_check CHECK (extract(isodow FROM week) = 1),
    CONSTRAINT food_purchases_qty_check CHECK (qty IS NULL OR qty >= 0)
);

CREATE TABLE food_pantry_items (
    id            uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid             NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    ingredient_id uuid             REFERENCES food_ingredients (id) ON DELETE SET NULL,
    name          text             NOT NULL,
    qty           double precision,
    unit          text,
    level         text             NOT NULL DEFAULT 'have',
    location      text             NOT NULL DEFAULT 'pantry',
    expires_on    date,
    purchase_id   uuid             REFERENCES food_purchases (id) ON DELETE SET NULL,
    updated_by    uuid             REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz      NOT NULL DEFAULT now(),
    CONSTRAINT food_pantry_items_level_check CHECK (level IN ('have', 'low', 'out')),
    CONSTRAINT food_pantry_items_location_check CHECK (location IN ('fridge', 'freezer', 'pantry')),
    CONSTRAINT food_pantry_items_qty_check CHECK (qty IS NULL OR qty >= 0)
);
CREATE INDEX food_pantry_items_workspace_idx ON food_pantry_items (workspace_id);
CREATE INDEX food_pantry_items_ingredient_idx ON food_pantry_items (ingredient_id) WHERE ingredient_id IS NOT NULL;
CREATE INDEX food_pantry_items_purchase_idx ON food_pantry_items (purchase_id) WHERE purchase_id IS NOT NULL;

-- Lines added to a week's shopping list by hand, by voice or by an agent. The
-- computed part of the list is never stored (DESIGN §5).
CREATE TABLE food_shopping_manual (
    id            uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  uuid             NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    week          date             NOT NULL,
    ingredient_id uuid             REFERENCES food_ingredients (id) ON DELETE SET NULL,
    name          text             NOT NULL,
    qty           double precision,
    unit          text,
    added_by      uuid             REFERENCES users (id) ON DELETE SET NULL,
    origin        text             NOT NULL DEFAULT 'manual',
    created_at    timestamptz      NOT NULL DEFAULT now(),
    updated_at    timestamptz      NOT NULL DEFAULT now(),
    CONSTRAINT food_shopping_manual_origin_check CHECK (origin IN ('manual', 'voice', 'agent')),
    CONSTRAINT food_shopping_manual_week_check CHECK (extract(isodow FROM week) = 1),
    CONSTRAINT food_shopping_manual_qty_check CHECK (qty IS NULL OR qty >= 0)
);
CREATE INDEX food_shopping_manual_week_idx ON food_shopping_manual (workspace_id, week);

-- Corrections to the computed list: another quantity, or the line hidden.
CREATE TABLE food_shopping_overrides (
    workspace_id uuid             NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    week         date             NOT NULL,
    product_key  text             NOT NULL,
    qty          double precision,
    unit         text,
    hidden       boolean          NOT NULL DEFAULT false,
    updated_at   timestamptz      NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, week, product_key),
    CONSTRAINT food_shopping_overrides_week_check CHECK (extract(isodow FROM week) = 1),
    CONSTRAINT food_shopping_overrides_qty_check CHECK (qty IS NULL OR qty >= 0)
);

-- Operations already applied, so a retried request is idempotent; the same
-- op_id with another kind is a conflict.
CREATE TABLE food_applied_ops (
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    op_id        text        NOT NULL,
    kind         text        NOT NULL,
    applied_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, op_id)
);

-- Rate limits of the external services (voice, import). A row is written
-- before the call; a job deletes rows older than a day.
CREATE TABLE food_rate_events (
    user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind    text        NOT NULL,
    at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT food_rate_events_kind_check CHECK (kind IN ('voice', 'import'))
);
CREATE INDEX food_rate_events_idx ON food_rate_events (user_id, kind, at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_rate_events;
DROP TABLE food_applied_ops;
DROP TABLE food_shopping_overrides;
DROP TABLE food_shopping_manual;
DROP TABLE food_pantry_items;
DROP TABLE food_purchases;
DROP TABLE food_plan_comments;
DROP TABLE food_plan_entries;
DROP TABLE food_favorites;
DROP TABLE food_recipe_feedback;
DROP TABLE food_member_prefs;
DROP TABLE food_prefs;
-- +goose StatementEnd
