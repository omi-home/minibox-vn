-- name: ListStaff :many
SELECT a.id,
       a.display_name,
       a.email,
       a.status,
       (tc.confirmed_at IS NOT NULL)::boolean AS mfa_enabled,
       ls.last_sign_in_at::timestamptz AS last_sign_in_at,
       a.version,
       COALESCE((SELECT jsonb_agg(aa ORDER BY aa.position, aa.assignment_id)
                 FROM (SELECT r.position,
                              ra.id AS assignment_id,
                              jsonb_build_object(
                                  'role_code', r.code,
                                  'role_name', r.name,
                                  'farms', COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                                                    FROM role_assignment_scope ras
                                                    WHERE ras.role_assignment_id = ra.id AND ras.kind = 'farm'), ARRAY[]::text[]),
                                  'warehouses', COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                                                          FROM role_assignment_scope ras
                                                          WHERE ras.role_assignment_id = ra.id AND ras.kind = 'warehouse'), ARRAY[]::text[])
                               ) AS aa
                       FROM role_assignment ra
                       JOIN role r ON r.id = ra.role_id
                       WHERE ra.account_id = a.id) aa), '[]'::jsonb)::jsonb AS assignments_json,
        ((a.status = 'active'
         AND EXISTS (SELECT 1
                     FROM role_assignment ra_owner
                     JOIN role r_owner ON r_owner.id = ra_owner.role_id AND r_owner.code = 'owner'
                     WHERE ra_owner.account_id = a.id
                       AND NOT EXISTS (SELECT 1 FROM role_assignment_scope ras_owner
                                       WHERE ras_owner.role_assignment_id = ra_owner.id))
         AND (SELECT count(*)
              FROM role_assignment ra_all
              JOIN role r_all ON r_all.id = ra_all.role_id AND r_all.code = 'owner'
              JOIN account a_all ON a_all.id = ra_all.account_id AND a_all.kind = 'staff' AND a_all.status = 'active'
              WHERE NOT EXISTS (SELECT 1 FROM role_assignment_scope ras_all
                                WHERE ras_all.role_assignment_id = ra_all.id)) = 1))::boolean AS last_active_owner
FROM account a
LEFT JOIN totp_credential tc ON tc.account_id = a.id
LEFT JOIN LATERAL (SELECT max(rs.created_at) AS last_sign_in_at
                   FROM refresh_session rs
                   WHERE rs.account_id = a.id AND 'mfa' = ANY(rs.authentication_methods)) ls ON true
WHERE a.kind = 'staff'
ORDER BY a.display_name, a.id;

-- name: GetStaff :one
SELECT a.id,
       a.display_name,
       a.email,
       a.status,
       (tc.confirmed_at IS NOT NULL)::boolean AS mfa_enabled,
       ls.last_sign_in_at::timestamptz AS last_sign_in_at,
       a.version,
       COALESCE((SELECT jsonb_agg(aa ORDER BY aa.position, aa.assignment_id)
                 FROM (SELECT r.position,
                              ra.id AS assignment_id,
                              jsonb_build_object(
                                  'role_code', r.code,
                                  'role_name', r.name,
                                  'farms', COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                                                    FROM role_assignment_scope ras
                                                    WHERE ras.role_assignment_id = ra.id AND ras.kind = 'farm'), ARRAY[]::text[]),
                                  'warehouses', COALESCE((SELECT array_agg(ras.code ORDER BY ras.created_at, ras.id)
                                                          FROM role_assignment_scope ras
                                                          WHERE ras.role_assignment_id = ra.id AND ras.kind = 'warehouse'), ARRAY[]::text[])
                               ) AS aa
                       FROM role_assignment ra
                       JOIN role r ON r.id = ra.role_id
                       WHERE ra.account_id = a.id) aa), '[]'::jsonb)::jsonb AS assignments_json,
        ((a.status = 'active'
         AND EXISTS (SELECT 1
                     FROM role_assignment ra_owner
                     JOIN role r_owner ON r_owner.id = ra_owner.role_id AND r_owner.code = 'owner'
                     WHERE ra_owner.account_id = a.id
                       AND NOT EXISTS (SELECT 1 FROM role_assignment_scope ras_owner
                                       WHERE ras_owner.role_assignment_id = ra_owner.id))
         AND (SELECT count(*)
              FROM role_assignment ra_all
              JOIN role r_all ON r_all.id = ra_all.role_id AND r_all.code = 'owner'
              JOIN account a_all ON a_all.id = ra_all.account_id AND a_all.kind = 'staff' AND a_all.status = 'active'
              WHERE NOT EXISTS (SELECT 1 FROM role_assignment_scope ras_all
                                WHERE ras_all.role_assignment_id = ra_all.id)) = 1))::boolean AS last_active_owner
FROM account a
LEFT JOIN totp_credential tc ON tc.account_id = a.id
LEFT JOIN LATERAL (SELECT max(rs.created_at) AS last_sign_in_at
                   FROM refresh_session rs
                   WHERE rs.account_id = a.id AND 'mfa' = ANY(rs.authentication_methods)) ls ON true
WHERE a.id = $1 AND a.kind = 'staff';
