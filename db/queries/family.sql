-- What the members of a family see of it (spec 02, FamilyService).

-- name: ListFamilyMembers :many
SELECT id, display_name, role FROM memberships
WHERE family_id = $1
ORDER BY display_name, id;

-- name: MemberUser :one
-- The user behind a member of the family, and of no other one.
SELECT user_id FROM memberships WHERE id = $1 AND family_id = $2;
