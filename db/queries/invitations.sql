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
INSERT INTO invitations (family_id, role, token_hash, created_by, expires_at)
VALUES (
    sqlc.arg(family_id), sqlc.arg(role), sqlc.arg(token_hash),
    sqlc.narg(created_by), sqlc.arg(expires_at)
);
