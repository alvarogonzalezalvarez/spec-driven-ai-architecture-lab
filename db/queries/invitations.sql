-- Invitations (spec 02). The bootstrap queries run as giftlist_owner:
-- giftlist_app cannot create families.

-- name: UpsertFamily :one
-- The no-op update locks the row until commit, so concurrent bootstraps of a
-- family take turns.
INSERT INTO families (name) VALUES ($1)
ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name
RETURNING id;

-- name: RevokeBootstrapInvitations :execrows
UPDATE invitations SET revoked_at = sqlc.arg(now)
WHERE family_id = sqlc.arg(family_id)
  AND created_by IS NULL
  AND accepted_at IS NULL
  AND revoked_at IS NULL;

-- name: CreateInvitation :exec
INSERT INTO invitations (family_id, role, label, token_hash, created_by, expires_at)
VALUES (
    sqlc.arg(family_id), sqlc.arg(role), sqlc.arg(label), sqlc.arg(token_hash),
    sqlc.narg(created_by), sqlc.arg(expires_at)
);

-- The queries below run as giftlist_app. An invitation is pending until it is
-- accepted, revoked or expired.

-- name: FamilyName :one
SELECT name FROM families WHERE id = $1;

-- name: ListInvitations :many
SELECT id, role, label, created_at, expires_at
FROM invitations
WHERE family_id = sqlc.arg(family_id)
  AND accepted_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > sqlc.arg(now)
ORDER BY created_at DESC, id DESC;

-- name: RevokeInvitation :execrows
UPDATE invitations SET revoked_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND family_id = sqlc.arg(family_id)
  AND accepted_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > sqlc.arg(now);

-- name: PendingInvitation :one
SELECT i.id, i.family_id, f.name AS family_name, i.role, i.codes_sent
FROM invitations i
JOIN families f ON f.id = i.family_id
WHERE i.token_hash = sqlc.arg(token_hash)
  AND i.accepted_at IS NULL
  AND i.revoked_at IS NULL
  AND i.expires_at > sqlc.arg(now);

-- name: ClaimInvitation :one
-- Consumes a pending invitation. The row lock makes concurrent acceptances take
-- turns, and only the first finds it pending.
UPDATE invitations SET accepted_at = sqlc.arg(now)
WHERE token_hash = sqlc.arg(token_hash)
  AND accepted_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > sqlc.arg(now)
RETURNING id, family_id, role;

-- name: SetInvitationAcceptedBy :exec
UPDATE invitations SET accepted_by = sqlc.arg(user_id) WHERE id = sqlc.arg(id);

-- name: CountInvitationCode :execrows
-- One of the codes that an invitation can cause in its lifetime (ADR-003).
UPDATE invitations SET codes_sent = codes_sent + 1
WHERE id = sqlc.arg(id) AND codes_sent < sqlc.arg(max_codes)::int;
