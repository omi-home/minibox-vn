-- name: CountFilteredAudit :one
SELECT count(*)
FROM audit_log al
WHERE (sqlc.narg('actor_id')::uuid IS NULL OR al.actor_account_id = sqlc.narg('actor_id'))
  AND (sqlc.narg('subject_id')::uuid IS NULL OR al.actor_account_id = sqlc.narg('subject_id') OR al.target_id = sqlc.narg('subject_id'))
  AND (sqlc.narg('action_filter')::text IS NULL OR sqlc.narg('action_filter') = '' OR al.action = sqlc.narg('action_filter'))
  AND (sqlc.narg('from_at')::timestamptz IS NULL OR al.created_at >= sqlc.narg('from_at'))
  AND (sqlc.narg('to_at')::timestamptz IS NULL OR al.created_at < sqlc.narg('to_at'));

-- name: ListFilteredAudit :many
SELECT al.id,
       al.created_at,
       COALESCE(acc.display_name, al.actor_name, '') AS actor_name_resolved,
       al.action,
       al.target_name,
       al.before_values,
       al.after_values
FROM audit_log al
LEFT JOIN account acc ON acc.id = al.actor_account_id
WHERE (sqlc.narg('actor_id')::uuid IS NULL OR al.actor_account_id = sqlc.narg('actor_id'))
  AND (sqlc.narg('subject_id')::uuid IS NULL OR al.actor_account_id = sqlc.narg('subject_id') OR al.target_id = sqlc.narg('subject_id'))
  AND (sqlc.narg('action_filter')::text IS NULL OR sqlc.narg('action_filter') = '' OR al.action = sqlc.narg('action_filter'))
  AND (sqlc.narg('from_at')::timestamptz IS NULL OR al.created_at >= sqlc.narg('from_at'))
  AND (sqlc.narg('to_at')::timestamptz IS NULL OR al.created_at < sqlc.narg('to_at'))
ORDER BY al.created_at DESC, al.id DESC
LIMIT sqlc.arg('limit_rows') OFFSET sqlc.arg('offset_rows');
