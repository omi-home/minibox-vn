-- name: ListRoles :many
SELECT * FROM role ORDER BY position;

-- name: GetRoleForUpdate :one
SELECT * FROM role WHERE code = $1 FOR UPDATE;

-- name: ListRolePermissions :many
SELECT permission_code FROM role_permission WHERE role_id = $1 ORDER BY permission_code;

-- name: ListAllRolePermissions :many
SELECT role_id, permission_code FROM role_permission ORDER BY role_id, permission_code;

-- name: UpdateRole :execrows
UPDATE role
SET version = version + 1, updated_at = $2
WHERE id = $1 AND version = $3;

-- name: DeleteRolePermissions :exec
DELETE FROM role_permission WHERE role_id = $1;

-- name: InsertRolePermission :exec
INSERT INTO role_permission (id, role_id, permission_code, created_at, updated_at)
VALUES ($1, $2, $3, $4, $4);
