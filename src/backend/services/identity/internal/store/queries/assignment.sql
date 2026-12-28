-- name: GetRoleIDByCode :one
SELECT id FROM role WHERE code = $1;

-- name: DeleteRoleAssignments :exec
DELETE FROM role_assignment WHERE account_id = $1;

-- name: InsertRoleAssignment :exec
INSERT INTO role_assignment (id, account_id, role_id, created_at, updated_at)
VALUES ($1, $2, $3, $4, $4);

-- name: InsertRoleAssignmentScope :exec
INSERT INTO role_assignment_scope (id, role_assignment_id, kind, code, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5);

-- name: ListGrants :many
SELECT r.code AS role_code, r.name AS role_name,
       COALESCE((SELECT array_agg(rp.permission_code ORDER BY rp.permission_code)
                 FROM role_permission rp WHERE rp.role_id = r.id), ARRAY[]::text[])::text[] AS permissions,
       COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                 FROM role_assignment_scope ras
                 WHERE ras.role_assignment_id = ra.id AND ras.kind = 'farm'), ARRAY[]::text[])::text[] AS farms,
       COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                 FROM role_assignment_scope ras
                 WHERE ras.role_assignment_id = ra.id AND ras.kind = 'warehouse'), ARRAY[]::text[])::text[] AS warehouses
FROM role_assignment ra
JOIN role r ON r.id = ra.role_id
WHERE ra.account_id = $1
ORDER BY r.position, ra.id;

-- name: CountActiveOwners :one
SELECT count(*)
FROM role_assignment ra
JOIN role r ON r.id = ra.role_id AND r.code = 'owner'
JOIN account a ON a.id = ra.account_id AND a.kind = 'staff' AND a.status = 'active'
WHERE NOT EXISTS (SELECT 1 FROM role_assignment_scope ras WHERE ras.role_assignment_id = ra.id);
