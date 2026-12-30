-- Operator commands (spec 02, "CLI"). They run as giftlist_owner: giftlist_app
-- cannot update or delete users.

-- name: ListUsers :many
-- One row per membership, and one for a user without any.
SELECT u.id, u.disabled_at, f.name AS family_name, m.role, m.display_name
FROM users u
LEFT JOIN memberships m ON m.user_id = u.id
LEFT JOIN families f ON f.id = m.family_id
ORDER BY u.id, m.created_at, m.id;

-- name: UserExists :one
SELECT id FROM users WHERE id = $1;

-- name: DisableUser :execrows
-- A user already disabled keeps the time of the first command.
UPDATE users SET disabled_at = coalesce(disabled_at, sqlc.arg(now)) WHERE id = sqlc.arg(id);

-- name: EnableUser :execrows
UPDATE users SET disabled_at = NULL WHERE id = $1;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = $1;

-- name: RevokeUserInvitations :execrows
-- The pending invitations that a user created.
UPDATE invitations SET revoked_at = sqlc.arg(now)
WHERE created_by = sqlc.arg(user_id)::uuid
  AND accepted_at IS NULL
  AND revoked_at IS NULL;

-- name: LockSessionsTable :exec
-- Waits for the logins that are writing and holds off new ones until commit,
-- those of users created meanwhile included. Plain reads go on, but every
-- authenticated request records its use of the session and waits.
LOCK TABLE sessions IN EXCLUSIVE MODE;

-- name: EndAllSessions :execrows
DELETE FROM sessions;
