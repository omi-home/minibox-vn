-- name: InsertSession :exec
INSERT INTO refresh_session (id, account_id, authenticated_at, last_refreshed_at, expires_at, revoked_at, created_at, updated_at, authentication_methods)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: InsertRefreshToken :exec
INSERT INTO refresh_token (id, session_id, token_hash, used_at, created_at, updated_at)
VALUES ($1, $2, $3, NULL, $4, $4);

-- name: GetSessionByTokenForUpdate :one
SELECT s.id, s.account_id, s.authenticated_at, s.last_refreshed_at, s.expires_at, s.revoked_at,
       s.created_at, s.updated_at, s.authentication_methods, (t.used_at IS NOT NULL)::boolean AS used
FROM refresh_token t
JOIN refresh_session s ON s.id = t.session_id
WHERE t.token_hash = $1
FOR UPDATE OF s, t;

-- name: UpdateSession :exec
UPDATE refresh_session
SET authenticated_at = $2, last_refreshed_at = $3, expires_at = $4, revoked_at = $5,
    authentication_methods = $6, updated_at = $7
WHERE id = $1;

-- name: MarkRefreshTokenUsed :exec
UPDATE refresh_token SET used_at = $2, updated_at = $2 WHERE token_hash = $1;

-- name: RevokeAllSessions :exec
UPDATE refresh_session
SET revoked_at = sqlc.arg('revoked_at'), updated_at = sqlc.arg('revoked_at')
WHERE account_id = sqlc.arg('account_id') AND revoked_at IS NULL AND id IS DISTINCT FROM sqlc.narg('except')::uuid;
