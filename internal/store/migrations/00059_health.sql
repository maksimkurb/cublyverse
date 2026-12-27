-- +goose Up
-- +goose StatementBegin
-- «Здоровье»: a personal diary of blood pressure, blood sugar and weight. It
-- belongs to one user; other people may only read it (health_shares).
CREATE TABLE health_profiles (
    user_id    uuid         PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    birth_date date,
    height_cm  numeric(4,1) CHECK (height_cm BETWEEN 50 AND 250),
    -- A known heart, vessel or kidney disease or diabetes: lowers the goal.
    high_risk  boolean      NOT NULL DEFAULT false,
    updated_at timestamptz  NOT NULL DEFAULT now()
);

-- The assessment is not stored: it is computed on reading.
CREATE TABLE health_readings (
    id           uuid         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid         NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Chosen by the client, so a repeated request does not add a second row.
    client_id    uuid         NOT NULL,
    kind         text         NOT NULL CHECK (kind IN ('pressure', 'glucose', 'weight')),
    measured_at  timestamptz  NOT NULL,
    systolic     smallint     CHECK (systolic BETWEEN 50 AND 300),
    diastolic    smallint     CHECK (diastolic BETWEEN 30 AND 200),
    pulse        smallint     CHECK (pulse BETWEEN 30 AND 250),
    glucose      numeric(3,1) CHECK (glucose BETWEEN 1 AND 40),
    glucose_when text         CHECK (glucose_when IN ('fasting', 'after_meal', 'other')),
    weight_kg    numeric(4,1) CHECK (weight_kg BETWEEN 20 AND 400),
    note         text         NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
    created_at   timestamptz  NOT NULL DEFAULT now(),
    UNIQUE (user_id, client_id),
    -- A NULL passes a CHECK silently, so the required fields are counted.
    CONSTRAINT health_readings_fields_check CHECK (CASE kind
        WHEN 'pressure' THEN num_nonnulls(systolic, diastolic) = 2 AND systolic > diastolic
             AND num_nonnulls(glucose, glucose_when, weight_kg) = 0
        WHEN 'glucose' THEN num_nonnulls(glucose, glucose_when) = 2
             AND num_nonnulls(systolic, diastolic, pulse, weight_kg) = 0
        ELSE weight_kg IS NOT NULL
             AND num_nonnulls(systolic, diastolic, pulse, glucose, glucose_when) = 0
    END)
);
CREATE INDEX health_readings_user_idx ON health_readings (user_id, kind, measured_at DESC);

CREATE TABLE health_shares (
    owner_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    viewer_id  uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, viewer_id),
    CHECK (owner_id <> viewer_id)
);
CREATE INDEX health_shares_viewer_idx ON health_shares (viewer_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE health_shares;
DROP TABLE health_readings;
DROP TABLE health_profiles;
-- +goose StatementEnd
