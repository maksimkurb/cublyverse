-- +goose Up
-- +goose StatementBegin
-- «Покушать»: cooking timers live on the server, so leaving the page never
-- loses one. A timer is shared by the members of the space; the alert goes to
-- the member who started it.
CREATE TABLE food_timers (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid        NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    label        text        NOT NULL,
    seconds      integer     NOT NULL CHECK (seconds BETWEEN 1 AND 86400),
    ends_at      timestamptz NOT NULL,
    fired_at     timestamptz,
    cancelled_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
-- The scheduler claims due timers every few seconds.
CREATE INDEX food_timers_due_idx ON food_timers (ends_at)
    WHERE fired_at IS NULL AND cancelled_at IS NULL;
CREATE INDEX food_timers_workspace_idx ON food_timers (workspace_id, ends_at);

-- The phone each member picked among the Home Assistant mobile apps.
CREATE TABLE food_timer_phones (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    service      text NOT NULL,
    platform     text NOT NULL CHECK (platform IN ('android', 'ios')),
    PRIMARY KEY (workspace_id, user_id)
);

-- The voice speakers of Home Assistant that announce due timers, shared by
-- the space.
CREATE TABLE food_timer_speakers (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    entity_id    text NOT NULL,
    PRIMARY KEY (workspace_id, entity_id)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE food_timer_speakers;
DROP TABLE food_timer_phones;
DROP TABLE food_timers;
-- +goose StatementEnd
