-- Users, identities and addresses (spec 02, "Outcome of a proof" and "One
-- address, one user").

-- name: IdentityUser :one
SELECT i.user_id, u.disabled_at
FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.issuer = sqlc.arg(issuer) AND i.subject = sqlc.arg(subject);

-- name: AddressOwner :one
SELECT a.user_id, u.disabled_at
FROM verified_addresses a
JOIN users u ON u.id = a.user_id
WHERE a.address = $1;

-- name: ListIdentities :many
SELECT provider, verified_email FROM identities
WHERE user_id = $1
ORDER BY provider;

-- name: DeleteIdentity :exec
DELETE FROM identities WHERE user_id = sqlc.arg(user_id) AND provider = sqlc.arg(provider);

-- name: InsertUser :one
INSERT INTO users DEFAULT VALUES RETURNING id;

-- name: InsertVerifiedAddress :exec
INSERT INTO verified_addresses (address, user_id) VALUES ($1, $2);

-- name: InsertIdentity :exec
INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
VALUES (
    sqlc.arg(user_id), sqlc.arg(provider), sqlc.arg(issuer), sqlc.arg(subject),
    sqlc.narg(verified_email)
);

-- name: InsertMembership :one
-- No row when the user is already in the family.
INSERT INTO memberships (user_id, family_id, role, display_name, created_at)
VALUES (
    sqlc.arg(user_id), sqlc.arg(family_id), sqlc.arg(role), sqlc.arg(display_name),
    sqlc.arg(created_at)
)
ON CONFLICT (user_id, family_id) DO NOTHING
RETURNING id;

-- name: IdentityAddress :one
SELECT verified_email FROM identities
WHERE issuer = sqlc.arg(issuer) AND subject = sqlc.arg(subject);

-- name: SetIdentityAddress :exec
UPDATE identities SET verified_email = sqlc.narg(verified_email)
WHERE issuer = sqlc.arg(issuer) AND subject = sqlc.arg(subject);

-- name: DeleteUnusedAddress :exec
DELETE FROM verified_addresses a
WHERE a.address = $1
  AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.verified_email = a.address);
