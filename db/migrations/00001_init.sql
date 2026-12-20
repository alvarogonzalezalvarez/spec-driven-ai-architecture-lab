-- +goose Up
-- Runs as giftlist_owner (MIGRATE_DATABASE_URL).
--
-- Convention: default-deny. giftlist_app gets USAGE on the schema and nothing
-- else. Every migration that creates a table, sequence, function or procedure
-- must GRANT giftlist_app exactly what it needs, in that same migration, so the
-- exposure of each object is visible in that migration's diff, and column-level
-- or function-only designs (ADR-004, zero-leakage) never need a REVOKE to undo
-- a blanket grant. No default privilege grants access to anyone. The only
-- default privilege is a REVOKE, in db/init/01-roles.sql: it removes PUBLIC's
-- built-in EXECUTE on routines the owner creates, which would otherwise let
-- giftlist_app call them with no GRANT.
GRANT USAGE ON SCHEMA giftlist TO giftlist_app;

-- +goose Down
REVOKE USAGE ON SCHEMA giftlist FROM giftlist_app;
