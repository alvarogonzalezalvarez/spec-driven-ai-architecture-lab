-- +goose Up
-- Runs as giftlist_owner (MIGRATE_DATABASE_URL).
--
-- Convention: default-deny. giftlist_app gets USAGE on the schema and nothing
-- else. Every migration that creates a table, sequence or function must GRANT
-- giftlist_app exactly what it needs, in that same migration, so the exposure of
-- each object is visible in that migration's diff, and column-level or
-- function-only designs (ADR-004, zero-leakage) never need a REVOKE to undo a
-- blanket grant. There is deliberately no ALTER DEFAULT PRIVILEGES.
GRANT USAGE ON SCHEMA giftlist TO giftlist_app;

-- +goose Down
REVOKE USAGE ON SCHEMA giftlist FROM giftlist_app;
