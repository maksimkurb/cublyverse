-- +goose Up
-- +goose StatementBegin
-- «Покушать»: the shared recipe catalogue and its reference tables
-- (docs/food/DESIGN.md §2). Catalogue recipes have workspace_id NULL and are
-- written only by importers; a recipe a family adds itself belongs to its
-- space. The reference tables are filled by `cublyverse food seed`.
--
-- This is the first migration that creates an extension. pg_trgm has been a
-- trusted extension since PostgreSQL 13, so the role that owns the database may
-- create it.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Ingredient synonyms as one searchable string. array_to_string is only STABLE,
-- which an index expression may not use; for text[] its result never changes.
-- Index builds run with a restricted search_path, so the function pins its own
-- to find craft_search_text.
CREATE FUNCTION food_synonyms_text(synonyms text[]) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE
SET search_path = pg_catalog, public
AS $$
    SELECT craft_search_text(array_to_string(synonyms, ' '))
$$;

CREATE TABLE food_sources (
    code        text    PRIMARY KEY,
    name        text    NOT NULL,
    enabled     boolean NOT NULL DEFAULT true,
    attribution text    NOT NULL DEFAULT ''
);

CREATE TABLE food_aisles (
    code text    PRIMARY KEY,
    name text    NOT NULL,
    sort integer NOT NULL DEFAULT 0
);

CREATE TABLE food_equipment (
    code text    PRIMARY KEY,
    name text    NOT NULL,
    sort integer NOT NULL DEFAULT 0
);

CREATE TABLE food_cuisines (
    code     text    PRIMARY KEY,
    name     text    NOT NULL,
    familiar boolean NOT NULL DEFAULT false
);

CREATE TABLE food_ingredients (
    id                uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    name              text             NOT NULL,
    synonyms          text[]           NOT NULL DEFAULT '{}',
    aisle             text             NOT NULL DEFAULT 'other' REFERENCES food_aisles (code),
    protein_kind      text             NOT NULL DEFAULT 'none',
    piece_grams       double precision,
    ml_grams          double precision,
    staple            boolean          NOT NULL DEFAULT false,
    spicy             boolean          NOT NULL DEFAULT false,
    -- Nutrients per 100 g; NULL means unknown.
    kcal              double precision,
    protein           double precision,
    fat               double precision,
    carbs             double precision,
    fiber             double precision,
    allergens         text[]           NOT NULL DEFAULT '{}',
    fdc_id            integer,
    default_shelf_days integer,
    status            text             NOT NULL DEFAULT 'approved',
    CONSTRAINT food_ingredients_name_key UNIQUE (name),
    CONSTRAINT food_ingredients_status_check CHECK (status IN ('approved', 'draft')),
    CONSTRAINT food_ingredients_protein_kind_check
        CHECK (protein_kind IN ('chicken', 'beef', 'pork', 'lamb', 'fish', 'legume', 'dairy', 'egg', 'none')),
    CONSTRAINT food_ingredients_allergens_check CHECK (allergens <@ ARRAY[
        'gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soy', 'milk', 'nuts',
        'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']),
    CONSTRAINT food_ingredients_shelf_check CHECK (default_shelf_days IS NULL OR default_shelf_days > 0)
);

-- "Which ingredient is this word": the name and the synonyms are matched by
-- trigram similarity on the folded text (ё as е, lower case).
CREATE INDEX food_ingredients_name_trgm ON food_ingredients USING gin (craft_search_text(name) gin_trgm_ops);
CREATE INDEX food_ingredients_synonyms_trgm ON food_ingredients USING gin (food_synonyms_text(synonyms) gin_trgm_ops);

CREATE TABLE food_ingredient_unmatched (
    raw_norm               text        PRIMARY KEY,
    example_raw            text        NOT NULL,
    seen_count             integer     NOT NULL DEFAULT 1,
    first_seen_at          timestamptz NOT NULL DEFAULT now(),
    resolved_ingredient_id uuid        REFERENCES food_ingredients (id) ON DELETE SET NULL
);

CREATE TABLE food_known_dishes (
    dedupe_key text PRIMARY KEY,
    title      text NOT NULL,
    kind       text NOT NULL,
    CONSTRAINT food_known_dishes_kind_check CHECK (kind IN ('liked', 'avoid'))
);

CREATE TABLE food_import_runs (
    source      text        NOT NULL REFERENCES food_sources (code),
    started_at  timestamptz NOT NULL DEFAULT now(),
    cursor      jsonb,
    stats       jsonb       NOT NULL DEFAULT '{}',
    finished_at timestamptz,
    PRIMARY KEY (source, started_at)
);

CREATE TABLE food_recipes (
    id                 uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Source: NULL workspace_id is the shared catalogue.
    workspace_id       uuid             REFERENCES workspaces (id) ON DELETE CASCADE,
    source             text             NOT NULL REFERENCES food_sources (code),
    source_id          text             NOT NULL,
    source_url         text,
    source_lastmod     timestamptz,
    content_hash       text,
    imported_at        timestamptz      NOT NULL DEFAULT now(),
    hidden_at          timestamptz,
    -- Duplicates and rating.
    canonical_id       uuid             REFERENCES food_recipes (id) ON DELETE SET NULL,
    dedupe_key         text,
    rating_value       double precision,
    rating_count       integer          NOT NULL DEFAULT 0,
    views              bigint           NOT NULL DEFAULT 0,
    likes              integer          NOT NULL DEFAULT 0,
    rating_bayes       double precision NOT NULL DEFAULT 0,
    -- Description.
    title              text             NOT NULL,
    description        text             NOT NULL DEFAULT '',
    cuisine            text             REFERENCES food_cuisines (code),
    course             text[]           NOT NULL DEFAULT '{}',
    dish_type          text             NOT NULL DEFAULT 'other',
    protein_kind       text             NOT NULL DEFAULT 'none',
    servings           integer          NOT NULL DEFAULT 1,
    total_min          integer,
    image_url          text,
    -- Nutrition per serving.
    kcal               double precision,
    protein            double precision,
    fat                double precision,
    carbs              double precision,
    fiber              double precision,
    fiber_partial      boolean          NOT NULL DEFAULT false,
    labels             text[]           NOT NULL DEFAULT '{}',
    -- Allergens are computed (DESIGN §4).
    allergens          text[]           NOT NULL DEFAULT '{}',
    all_matched        boolean          NOT NULL DEFAULT false,
    -- Search: the title weighs more than the description.
    search             tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('russian', craft_search_text(title)), 'A') ||
        setweight(to_tsvector('russian', craft_search_text(description)), 'B')
    ) STORED,
    steps_annotated_at timestamptz,
    CONSTRAINT food_recipes_dish_type_check CHECK (dish_type IN
        ('soup', 'stew', 'main', 'side', 'salad', 'porridge', 'breakfast', 'bake', 'dessert', 'drink', 'other')),
    CONSTRAINT food_recipes_protein_kind_check
        CHECK (protein_kind IN ('chicken', 'beef', 'pork', 'lamb', 'fish', 'legume', 'dairy', 'egg', 'none')),
    CONSTRAINT food_recipes_labels_check CHECK (labels <@ ARRAY['fiber_high', 'low_fat']),
    CONSTRAINT food_recipes_allergens_check CHECK (allergens <@ ARRAY[
        'gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soy', 'milk', 'nuts',
        'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']),
    CONSTRAINT food_recipes_servings_check CHECK (servings > 0),
    CONSTRAINT food_recipes_total_min_check CHECK (total_min IS NULL OR total_min >= 0)
);

-- One row per source recipe in the catalogue or in one space.
CREATE UNIQUE INDEX food_recipes_source_uidx
    ON food_recipes (source, source_id, coalesce(workspace_id, '00000000-0000-0000-0000-000000000000'::uuid));
CREATE INDEX food_recipes_search_idx ON food_recipes USING gin (search);
CREATE INDEX food_recipes_title_trgm ON food_recipes USING gin (craft_search_text(title) gin_trgm_ops);
CREATE INDEX food_recipes_allergens_idx ON food_recipes USING gin (allergens);
-- The ranked catalogue page: the main versions only, best first.
CREATE INDEX food_recipes_rating_idx ON food_recipes (rating_bayes DESC, id)
    WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL;
CREATE INDEX food_recipes_workspace_idx ON food_recipes (workspace_id) WHERE workspace_id IS NOT NULL;
CREATE INDEX food_recipes_dedupe_idx ON food_recipes (dedupe_key) WHERE dedupe_key IS NOT NULL;
CREATE INDEX food_recipes_canonical_idx ON food_recipes (canonical_id) WHERE canonical_id IS NOT NULL;

CREATE TABLE food_recipe_ingredients (
    recipe_id     uuid             NOT NULL REFERENCES food_recipes (id) ON DELETE CASCADE,
    pos           integer          NOT NULL,
    group_name    text,
    ingredient_id uuid             REFERENCES food_ingredients (id) ON DELETE SET NULL,
    raw           text             NOT NULL,
    qty           double precision,
    qty_max       double precision,
    unit          text,
    grams         double precision,
    optional      boolean          NOT NULL DEFAULT false,
    is_main       boolean          NOT NULL DEFAULT false,
    PRIMARY KEY (recipe_id, pos)
);
CREATE INDEX food_recipe_ingredients_ingredient_idx ON food_recipe_ingredients (ingredient_id);

CREATE TABLE food_recipe_steps (
    recipe_id      uuid    NOT NULL REFERENCES food_recipes (id) ON DELETE CASCADE,
    pos            integer NOT NULL,
    text           text    NOT NULL,
    text_annotated text,
    refs           jsonb   NOT NULL DEFAULT '[]',
    timers         jsonb   NOT NULL DEFAULT '[]',
    image_url      text,
    PRIMARY KEY (recipe_id, pos)
);

CREATE TABLE food_recipe_equipment (
    recipe_id      uuid NOT NULL REFERENCES food_recipes (id) ON DELETE CASCADE,
    equipment_code text NOT NULL REFERENCES food_equipment (code),
    PRIMARY KEY (recipe_id, equipment_code)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_recipe_equipment;
DROP TABLE food_recipe_steps;
DROP TABLE food_recipe_ingredients;
DROP TABLE food_recipes;
DROP TABLE food_import_runs;
DROP TABLE food_known_dishes;
DROP TABLE food_ingredient_unmatched;
DROP TABLE food_ingredients;
DROP TABLE food_cuisines;
DROP TABLE food_equipment;
DROP TABLE food_aisles;
DROP TABLE food_sources;
DROP FUNCTION food_synonyms_text(text[]);
DROP EXTENSION pg_trgm;
-- +goose StatementEnd
