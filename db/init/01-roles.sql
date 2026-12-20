-- Database roles and schema: the single source (spec 01, ADR-004).
--
-- Run once, as the PostgreSQL superuser, by the image entrypoint on first
-- initialisation: Compose mounts this file into /docker-entrypoint-initdb.d and
-- the testcontainers setup applies the same file. There are no inline copies.
--
-- It is a psql script (it uses \getenv, \if and \gexec): the entrypoint runs
-- *.sql files through psql. Passwords come from the environment of that psql
-- process, so no secret lives in the repository:
--   GIFTLIST_OWNER_PASSWORD  password of giftlist_owner
--   GIFTLIST_APP_PASSWORD    password of giftlist_app
-- The script fails, creating nothing, when either one is unset or empty.
--
-- Roles:
--   giftlist_owner  owns the schema and runs migrations (DDL).
--   giftlist_app    runtime role: not the owner, never holds DDL rights.
-- Privileges of giftlist_app on the schema are granted by the migrations, not
-- here, and they are default-deny: see 00001_init.sql.

\set ON_ERROR_STOP on

-- Keep the passwords out of the server log: psql expands them into the text of
-- the statements below, and a failing statement (for example a role that
-- already exists) is logged in full at the default log_min_error_statement.
-- Both settings last only for this session; the init runs as superuser, so SET
-- is allowed.
SET log_statement = 'none';
SET log_min_error_statement = 'panic';

\getenv owner_password GIFTLIST_OWNER_PASSWORD
\getenv app_password GIFTLIST_APP_PASSWORD

-- \getenv leaves the psql variable unset when the environment variable is
-- missing; normalise to '' and fail on both missing and empty.
\if :{?owner_password}
\else
  \set owner_password ''
\endif
\if :{?app_password}
\else
  \set app_password ''
\endif
SELECT :'owner_password' = '' AS owner_missing, :'app_password' = '' AS app_missing \gset
\if :owner_missing
  DO $$ BEGIN RAISE EXCEPTION 'GIFTLIST_OWNER_PASSWORD is not set'; END $$;
\endif
\if :app_missing
  DO $$ BEGIN RAISE EXCEPTION 'GIFTLIST_APP_PASSWORD is not set'; END $$;
\endif

CREATE ROLE giftlist_owner LOGIN PASSWORD :'owner_password'
  NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE giftlist_app LOGIN PASSWORD :'app_password'
  NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;

-- The product lives in its own schema, owned by the migration role. goose keeps
-- its version table there too (the owner's search_path starts with it).
CREATE SCHEMA giftlist AUTHORIZATION giftlist_owner;
ALTER ROLE giftlist_owner SET search_path = giftlist;
ALTER ROLE giftlist_app SET search_path = giftlist;

-- Functions and procedures: PostgreSQL grants EXECUTE on every new one to
-- PUBLIC, and giftlist_app has USAGE on the schema, so without this it could
-- call any routine the owner creates, with no GRANT (default-deny would not
-- hold for function-only designs, ADR-004). This is a REVOKE, not a grant.
-- It is global for the owner role, with no IN SCHEMA: per-schema defaults are
-- added to the global ones and cannot remove PUBLIC's built-in EXECUTE
-- (PostgreSQL 18, ALTER DEFAULT PRIVILEGES). In this command FUNCTIONS also
-- covers procedures and aggregates. Each migration then grants EXECUTE by name.
ALTER DEFAULT PRIVILEGES FOR ROLE giftlist_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

-- In this database, nobody but the two roles (and superusers) may connect or
-- create temporary tables, and nobody may create objects in the public schema.
-- Other databases of the cluster (postgres, template1) keep PostgreSQL's
-- defaults; they hold no product data.
SELECT format('REVOKE ALL ON DATABASE %I FROM PUBLIC', current_database()) \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO giftlist_owner, giftlist_app',
              current_database()) \gexec
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
