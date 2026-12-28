-- +goose Up
-- Schema of spec 02, "Database": emailed codes and the record of code sends.
-- Runs as giftlist_owner; every table grants giftlist_app exactly what the spec
-- lists. No row-level security, as in 00002_auth.sql (spec 02, decision 10).

-- One row per code that can still be verified. The flow ID is the one that the
-- __Host-otp cookie carries. Only the HMAC of the code is stored.
CREATE TABLE login_codes (
    flow_id    uuid        PRIMARY KEY,
    purpose    text        NOT NULL CHECK (purpose IN ('sign_in', 'link', 'fresh', 'add_email')),
    address    text        NOT NULL CHECK (address <> ''),
    mac        bytea       NOT NULL CHECK (octet_length(mac) = 32),
    -- Fresh-login and add-email codes are also bound to their session.
    session_id uuid        REFERENCES sessions (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    attempts   integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    CHECK ((purpose IN ('fresh', 'add_email')) = (session_id IS NOT NULL))
);
GRANT SELECT, INSERT, DELETE, UPDATE (attempts) ON login_codes TO giftlist_app;

-- What the send limits count, over 24 hours at most. No foreign keys: ending a
-- session or deleting a user must not give back the sends already made.
CREATE TABLE code_sends (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    -- The budget: a code that confirms a link counts as a sign-in code.
    kind       text        NOT NULL CHECK (kind IN ('sign_in', 'fresh', 'add_email')),
    address    text        NOT NULL CHECK (address <> ''),
    -- Client IP, or /64 prefix for IPv6.
    client     text        NOT NULL,
    user_id    uuid,
    session_id uuid,
    sent_at    timestamptz NOT NULL
);
GRANT SELECT, INSERT, DELETE ON code_sends TO giftlist_app;

-- +goose Down
DROP TABLE code_sends;
DROP TABLE login_codes;
