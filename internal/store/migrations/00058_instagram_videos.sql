-- +goose Up
-- +goose StatementBegin
-- Instagram videos already uploaded to Telegram, so a repeated link is answered
-- without asking Instagram. Public posts only and nothing about who asked: the
-- table is shared by all users on purpose.
CREATE TABLE instagram_videos (
    shortcode  text        NOT NULL,
    slide      integer     NOT NULL DEFAULT 0 CHECK (slide >= 0),
    file_id    text        NOT NULL,
    file_kind  text        NOT NULL CHECK (file_kind IN ('video', 'animation')),
    caption    text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (shortcode, slide)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE instagram_videos;
-- +goose StatementEnd
