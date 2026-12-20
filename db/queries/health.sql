-- name: Ping :one
-- Liveness probe of the database for HealthService.Check.
SELECT 1::int4 AS ok;
