-- What the members of a family see of it (spec 02, FamilyService).

-- name: ListFamilyMembers :many
SELECT id, display_name, role FROM memberships
WHERE family_id = $1
ORDER BY display_name, id;
