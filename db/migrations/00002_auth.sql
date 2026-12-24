-- +goose Up
-- Schema of spec 02, "Database": families, users, identities, invitations and
-- sessions. Runs as giftlist_owner; every table grants giftlist_app exactly
-- what the spec lists (default-deny, see 00001_init.sql).
--
-- No table here has row-level security (spec 02, decision 10): they are read
-- before the member is known. Minimal grants and the viewer scope protect them.

CREATE TABLE families (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    name       text        NOT NULL UNIQUE CHECK (name <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT ON families TO giftlist_app;

CREATE TABLE users (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    disabled_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT, INSERT ON users TO giftlist_app;

-- The id of a membership is the member_id of the viewer scope.
CREATE TABLE memberships (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    family_id    uuid        NOT NULL REFERENCES families (id),
    role         text        NOT NULL CHECK (role IN ('admin', 'member')),
    display_name text        NOT NULL CHECK (display_name <> ''),
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, family_id),
    -- Target of the sessions foreign key.
    UNIQUE (id, user_id)
);
CREATE INDEX memberships_family_id_idx ON memberships (family_id);
GRANT SELECT, INSERT ON memberships TO giftlist_app;

-- One address, one user, at all times: identities can only reference an
-- address of their own user. The application stores addresses trimmed and
-- lowercased.
CREATE TABLE verified_addresses (
    address text PRIMARY KEY CHECK (address <> ''),
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    UNIQUE (address, user_id)
);
CREATE INDEX verified_addresses_user_id_idx ON verified_addresses (user_id);
GRANT SELECT, INSERT, DELETE ON verified_addresses TO giftlist_app;

CREATE TABLE identities (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider       text        NOT NULL CHECK (provider IN ('google', 'email')),
    issuer         text        NOT NULL CHECK (issuer <> ''),
    subject        text        NOT NULL CHECK (subject <> ''),
    verified_email text,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (issuer, subject),
    UNIQUE (user_id, provider),
    FOREIGN KEY (verified_email, user_id) REFERENCES verified_addresses (address, user_id),
    -- The subject of an email identity is its verified address.
    CHECK (provider <> 'email' OR (verified_email IS NOT NULL AND verified_email = subject))
);
GRANT SELECT, INSERT, DELETE, UPDATE (verified_email) ON identities TO giftlist_app;

CREATE TABLE invitations (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    family_id   uuid        NOT NULL REFERENCES families (id),
    role        text        NOT NULL CHECK (role IN ('admin', 'member')),
    token_hash  bytea       NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    -- NULL for the invitations that `app admin bootstrap` creates.
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    accepted_at timestamptz,
    accepted_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    revoked_at  timestamptz,
    codes_sent  integer     NOT NULL DEFAULT 0 CHECK (codes_sent >= 0)
);
CREATE INDEX invitations_family_id_idx ON invitations (family_id);
GRANT SELECT, INSERT, UPDATE (accepted_at, accepted_by, revoked_at, codes_sent)
    ON invitations TO giftlist_app;

CREATE TABLE sessions (
    id            uuid        PRIMARY KEY DEFAULT uuidv7(),
    token_hash    bytea       NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    membership_id uuid        NOT NULL,
    created_at    timestamptz NOT NULL,
    last_seen_at  timestamptz NOT NULL,
    fresh_at      timestamptz,
    user_agent    text        NOT NULL DEFAULT '',
    -- The active family of a session is always one of its own user's.
    FOREIGN KEY (membership_id, user_id) REFERENCES memberships (id, user_id) ON DELETE CASCADE
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);
GRANT SELECT, INSERT, DELETE, UPDATE (token_hash, membership_id, last_seen_at, fresh_at)
    ON sessions TO giftlist_app;

-- +goose Down
DROP TABLE sessions;
DROP TABLE invitations;
DROP TABLE identities;
DROP TABLE verified_addresses;
DROP TABLE memberships;
DROP TABLE users;
DROP TABLE families;
