-- name: ListRolesForRead :many
SELECT r.code,
       r.name,
       r.description,
       r.limitation,
       r.version,
       COALESCE((SELECT array_agg(rp.permission_code ORDER BY rp.permission_code)
                 FROM role_permission rp WHERE rp.role_id = r.id), ARRAY[]::text[])::text[] AS permissions,
       (SELECT count(*) FROM role_assignment ra WHERE ra.role_id = r.id) AS holder_count
FROM role r
ORDER BY r.position;

-- name: GetRoleForRead :one
SELECT r.code,
       r.name,
       r.description,
       r.limitation,
       r.version,
       COALESCE((SELECT array_agg(rp.permission_code ORDER BY rp.permission_code)
                 FROM role_permission rp WHERE rp.role_id = r.id), ARRAY[]::text[])::text[] AS permissions,
       (SELECT count(*) FROM role_assignment ra WHERE ra.role_id = r.id) AS holder_count,
       COALESCE((SELECT jsonb_agg(holder ORDER BY holder.display_name, holder.account_id)
                 FROM (SELECT a.id AS account_id,
                              a.display_name AS display_name,
                              COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                                        FROM role_assignment_scope ras
                                        WHERE ras.role_assignment_id = ra.id AND ras.kind = 'farm'), ARRAY[]::text[])::text[] AS farms,
                              COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                                        FROM role_assignment_scope ras
                                        WHERE ras.role_assignment_id = ra.id AND ras.kind = 'warehouse'), ARRAY[]::text[])::text[] AS warehouses
                       FROM role_assignment ra
                       JOIN account a ON a.id = ra.account_id
                       WHERE ra.role_id = r.id) holder), '[]'::jsonb) AS holders
FROM role r
WHERE r.code = $1;
