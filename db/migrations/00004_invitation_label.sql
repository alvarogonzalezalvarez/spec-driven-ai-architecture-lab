-- +goose Up
-- Schema of spec 02, "Database": whom an admin meant an invitation for. The
-- table grants of 00002_auth.sql cover the column: it is written at creation
-- and never updated.
ALTER TABLE invitations
    ADD COLUMN label text NOT NULL DEFAULT '' CHECK (char_length(label) <= 80);

-- +goose Down
ALTER TABLE invitations DROP COLUMN label;
