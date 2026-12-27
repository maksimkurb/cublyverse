-- +goose Up
-- +goose StatementBegin
-- The shape of Kubi the user chose. NULL means not chosen yet: the WebApp asks
-- on the first visit. Whoever is here already gets the cat without a question.
ALTER TABLE users ADD COLUMN mascot text
    CONSTRAINT users_mascot_check CHECK (mascot IN ('cat', 'cube', 'bunny', 'bear', 'frog', 'chick'));
UPDATE users SET mascot = 'cat';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE users DROP COLUMN mascot;
-- +goose StatementEnd
