-- +goose Up
-- +goose StatementBegin
-- The queue of messages to the messengers. A lane is one person in one
-- messenger: rows of a lane go out one by one in the order of seq, and lanes
-- never wait for each other.
CREATE TABLE outgoing_messages (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    seq             bigint      NOT NULL GENERATED ALWAYS AS IDENTITY,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Accounts to try, "platform:remote user id". The first one is the current
    -- one; the others are fallbacks for the same single copy.
    routes          text[]      NOT NULL,
    platform        text        NOT NULL GENERATED ALWAYS AS (split_part(routes[1], ':', 1)) STORED,
    kind            text        NOT NULL,
    -- The message; emptied when the row is finished.
    payload         jsonb       NOT NULL DEFAULT '{}'::jsonb,
    -- The message to edit or delete, or the one that was sent.
    sent            jsonb,
    -- A second message with the same key for the same person is not queued.
    dedupe_key      text,
    dedupe_slot     integer     NOT NULL DEFAULT 0,
    -- A newer message of a group replaces the waiting older ones.
    group_key       text        NOT NULL DEFAULT '',
    -- Which feature hears about the result, and its own reference.
    topic           text        NOT NULL DEFAULT '',
    ref             text        NOT NULL DEFAULT '',
    status          text        NOT NULL DEFAULT 'pending',
    attempts        integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    expires_at      timestamptz NOT NULL,
    locked_until    timestamptz,
    last_error      text,
    created_at      timestamptz NOT NULL,
    finished_at     timestamptz,
    CONSTRAINT outgoing_messages_routes_check CHECK (cardinality(routes) > 0),
    CONSTRAINT outgoing_messages_kind_check CHECK (kind IN ('send', 'edit', 'delete')),
    -- delivered: the messenger has it, the feature has not recorded it yet.
    CONSTRAINT outgoing_messages_status_check
        CHECK (status IN ('pending', 'delivered', 'done', 'failed', 'superseded')),
    CONSTRAINT outgoing_messages_dedupe_unique UNIQUE (user_id, dedupe_key, dedupe_slot)
);

CREATE INDEX outgoing_messages_lane_idx ON outgoing_messages (platform, user_id, seq)
    WHERE status IN ('pending', 'delivered');
CREATE INDEX outgoing_messages_finished_idx ON outgoing_messages (finished_at)
    WHERE finished_at IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE outgoing_messages;
-- +goose StatementEnd
