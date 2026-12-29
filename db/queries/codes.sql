-- Emailed codes and their send limits (spec 02, "Codes"). Times come from the
-- application clock.

-- name: LockCodeSends :exec
-- Serialises checking the limits, recording the send and storing the code. One
-- lock for all of them, because of the global limit. The two-key form cannot
-- collide with the one-key locks of LockUserSessions.
SELECT pg_advisory_xact_lock(1, 1);

-- name: DeleteExpiredLoginCodes :exec
-- Skips the codes that another transaction holds: a send must not wait for a
-- session that is ending, or for a verification. The next send deletes them.
DELETE FROM login_codes WHERE flow_id IN (
    SELECT c.flow_id FROM login_codes c WHERE c.expires_at <= sqlc.arg(now)
    FOR UPDATE SKIP LOCKED
);

-- name: DeleteOldCodeSends :exec
DELETE FROM code_sends WHERE sent_at <= sqlc.arg(before);

-- name: InsertLoginCode :exec
INSERT INTO login_codes (flow_id, purpose, address, mac, session_id, expires_at)
VALUES (
    sqlc.arg(flow_id), sqlc.arg(purpose), sqlc.arg(address), sqlc.arg(mac),
    sqlc.narg(session_id), sqlc.arg(expires_at)
);

-- name: LiveLoginCodeAddress :one
-- The address of a code that can still be verified. A code bound to a session is
-- only found for that session, any other only without one.
SELECT address FROM login_codes
WHERE flow_id = sqlc.arg(flow_id)
  AND purpose = sqlc.arg(purpose)
  AND session_id IS NOT DISTINCT FROM sqlc.narg(session_id)::uuid
  AND expires_at > sqlc.arg(now)
  AND attempts < sqlc.arg(max_attempts)::int;

-- name: CountLoginCodeAttempt :one
-- Counts the attempt before the code is compared. No row means there is nothing
-- left to try: unknown, of another session, expired or out of attempts.
UPDATE login_codes SET attempts = attempts + 1
WHERE flow_id = sqlc.arg(flow_id)
  AND purpose = sqlc.arg(purpose)
  AND session_id IS NOT DISTINCT FROM sqlc.narg(session_id)::uuid
  AND expires_at > sqlc.arg(now)
  AND attempts < sqlc.arg(max_attempts)::int
RETURNING address, mac;

-- name: DeleteLoginCode :execrows
-- Consuming a code: of concurrent requests, only one deletes it.
DELETE FROM login_codes WHERE flow_id = $1;

-- name: CountSignInSends :one
-- The sends of the sign-in budget in each window of ADR-003, "Send limits".
-- Rows older than 24 hours count in no window.
SELECT
    count(*) FILTER (WHERE sent_at > sqlc.arg(since_day)) AS total_day,
    count(*) FILTER (WHERE sent_at > sqlc.arg(since_day) AND address = sqlc.arg(address)) AS address_day,
    count(*) FILTER (WHERE sent_at > sqlc.arg(since_day) AND client = sqlc.arg(client)) AS client_day,
    count(*) FILTER (WHERE sent_at > sqlc.arg(since_hour) AND client = sqlc.arg(client)) AS client_hour,
    count(*) FILTER (WHERE sent_at > sqlc.arg(since_day)
        AND address = sqlc.arg(address) AND client = sqlc.arg(client)) AS pair_day,
    count(*) FILTER (WHERE sent_at > sqlc.arg(since_quarter)
        AND address = sqlc.arg(address) AND client = sqlc.arg(client)) AS pair_quarter
FROM code_sends
WHERE kind = 'sign_in';

-- name: CountFreshSends :one
-- The sends of the fresh-login budget in the last 24 hours.
SELECT
    count(*) AS total_day,
    count(*) FILTER (WHERE user_id = sqlc.arg(user_id)::uuid) AS user_day,
    count(*) FILTER (WHERE session_id = sqlc.arg(session_id)::uuid) AS session_day
FROM code_sends
WHERE kind = 'fresh' AND sent_at > sqlc.arg(since_day);

-- name: CountAddEmailSends :one
-- The sends of the add-email budget in the last 24 hours.
SELECT
    count(*) AS total_day,
    count(*) FILTER (WHERE user_id = sqlc.arg(user_id)::uuid) AS user_day,
    count(*) FILTER (WHERE address = sqlc.arg(address)) AS address_day
FROM code_sends
WHERE kind = 'add_email' AND sent_at > sqlc.arg(since_day);

-- name: InsertCodeSend :exec
INSERT INTO code_sends (kind, address, client, user_id, session_id, sent_at)
VALUES (
    sqlc.arg(kind), sqlc.arg(address), sqlc.arg(client),
    sqlc.narg(user_id), sqlc.narg(session_id), sqlc.arg(sent_at)
);
