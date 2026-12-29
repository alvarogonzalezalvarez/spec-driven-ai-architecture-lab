-- Sessions (spec 02, "Sessions"). Times come from the application clock, so
-- that expiry is testable; the database clock is not used.

-- name: LockUserSessions :exec
-- Serialises session creation per user, so that the limit holds under
-- concurrent logins. An advisory lock: giftlist_app may not lock users rows.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(user_id)::uuid::text, 0));

-- name: SessionMembership :one
-- The membership a new session starts in: the one asked for, else the oldest.
-- No row for a disabled user.
SELECT m.id
FROM memberships m
JOIN users u ON u.id = m.user_id
WHERE m.user_id = sqlc.arg(user_id)
  AND u.disabled_at IS NULL
  AND (sqlc.narg(membership_id)::uuid IS NULL OR m.id = sqlc.narg(membership_id))
ORDER BY m.created_at, m.id
LIMIT 1;

-- name: InsertSession :one
INSERT INTO sessions (token_hash, user_id, membership_id, created_at, last_seen_at, fresh_at, user_agent)
VALUES (
    sqlc.arg(token_hash), sqlc.arg(user_id), sqlc.arg(membership_id),
    sqlc.arg(now), sqlc.arg(now), sqlc.narg(fresh_at), sqlc.arg(user_agent)
)
RETURNING id;

-- name: SessionOwner :one
-- Whose session a token is, so that both users of a login that replaces it can
-- be locked first.
SELECT user_id FROM sessions WHERE token_hash = $1;

-- name: DeleteSessionByTokenHash :one
DELETE FROM sessions WHERE token_hash = $1 RETURNING user_id;

-- name: DeleteSession :one
-- By the session's own ID, which a rotation does not change: a sign-out ends
-- the session even if its token was replaced meanwhile.
DELETE FROM sessions WHERE id = $1 RETURNING user_id;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions
WHERE user_id = sqlc.arg(user_id)
  AND (last_seen_at <= sqlc.arg(idle_before) OR created_at <= sqlc.arg(created_before));

-- name: DeleteSessionsOverLimit :execrows
-- Keeps the session just created, whatever its place in the order, and the
-- most recently used of the others.
DELETE FROM sessions
WHERE id IN (
    SELECT s.id FROM sessions s
    WHERE s.user_id = sqlc.arg(user_id) AND s.id <> sqlc.arg(new_id)
    ORDER BY s.last_seen_at DESC, s.created_at DESC, s.id DESC
    OFFSET sqlc.arg(keep)::int
);

-- name: TouchSession :one
-- Validates a session and records its use in one statement: not expired, and
-- of an enabled user. The viewer scope comes from this row alone.
UPDATE sessions s
SET last_seen_at = sqlc.arg(now)
FROM users u, memberships m
WHERE s.token_hash = sqlc.arg(token_hash)
  AND s.last_seen_at > sqlc.arg(idle_before)
  AND s.created_at > sqlc.arg(created_before)
  AND u.id = s.user_id
  AND u.disabled_at IS NULL
  AND m.id = s.membership_id
RETURNING s.id, s.user_id, s.membership_id, m.family_id, m.role, s.created_at, s.fresh_at;

-- name: MembershipInFamily :one
SELECT id FROM memberships
WHERE user_id = sqlc.arg(user_id) AND family_id = sqlc.arg(family_id);

-- name: LockSession :one
-- Holds the session of a request until commit: it can neither end nor get a new
-- ID meanwhile. Taken before its codes, which ending it deletes.
SELECT id FROM sessions
WHERE id = sqlc.arg(id) AND token_hash = sqlc.arg(token_hash)
FOR UPDATE;

-- name: RotateSession :execrows
-- A new ID for the same session: created_at, and so the absolute lifetime,
-- stays. A NULL fresh_at leaves it as it is.
UPDATE sessions
SET token_hash = sqlc.arg(new_token_hash), membership_id = sqlc.arg(membership_id),
    fresh_at = coalesce(sqlc.narg(fresh_at), fresh_at)
WHERE id = sqlc.arg(id) AND token_hash = sqlc.arg(old_token_hash);

-- name: ListSessions :many
-- The sessions of a user that have not expired, the most recently used first.
SELECT id, created_at, last_seen_at, user_agent FROM sessions
WHERE user_id = sqlc.arg(user_id)
  AND last_seen_at > sqlc.arg(idle_before)
  AND created_at > sqlc.arg(created_before)
ORDER BY last_seen_at DESC, created_at DESC, id DESC;

-- name: EndUserSession :execrows
-- One session of one user: the ID of another user's ends nothing.
DELETE FROM sessions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: EndOtherSessions :execrows
DELETE FROM sessions WHERE user_id = sqlc.arg(user_id) AND id <> sqlc.arg(keep_id);

-- name: EndUserSessions :execrows
DELETE FROM sessions WHERE user_id = sqlc.arg(user_id);

-- name: ListMemberships :many
SELECT m.id, m.family_id, f.name AS family_name, m.role, m.display_name
FROM memberships m
JOIN families f ON f.id = m.family_id
WHERE m.user_id = $1
ORDER BY m.created_at, m.id;
