-- +goose Up
-- +goose StatementBegin
-- «Покушать» is the third mini-app that keeps its data in spaces. The module
-- tables arrive in later migrations; this one only lets a space be of the food
-- app.
ALTER TABLE workspaces DROP CONSTRAINT workspaces_app_check;
ALTER TABLE workspaces
    ADD CONSTRAINT workspaces_app_check CHECK (app IN ('warehouse', 'reminders', 'food'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- Development only: food spaces (and, through the cascades, their data) are
-- deleted so the narrower constraint can be restored.
DELETE FROM workspaces WHERE app = 'food';
ALTER TABLE workspaces DROP CONSTRAINT workspaces_app_check;
ALTER TABLE workspaces
    ADD CONSTRAINT workspaces_app_check CHECK (app IN ('warehouse', 'reminders'));
-- +goose StatementEnd
