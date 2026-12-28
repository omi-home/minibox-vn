-- name: InsertAccount :exec
INSERT INTO account (id, kind, email, email_normalized, username, display_name, password_hash, status, version, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: UpdateAccount :execrows
UPDATE account
SET email = $2, email_normalized = $3, username = $4, display_name = $5, password_hash = $6,
    status = $7, version = version + 1, updated_at = $8
WHERE id = $1 AND version = $9;

-- name: GetAccountByID :one
SELECT * FROM account WHERE id = $1;

-- FOR NO KEY UPDATE vẫn chặn Update và ForUpdate khác nhưng không chặn FOR KEY SHARE của kiểm khóa ngoại, tránh deadlock với luồng chèn dòng tham chiếu.
-- name: GetAccountForUpdate :one
SELECT * FROM account WHERE id = $1 FOR NO KEY UPDATE;

-- name: GetAccountByIdentifier :one
SELECT * FROM account WHERE email_normalized = $1 OR username = $1 LIMIT 1;

-- name: GetFirstStaff :one
SELECT * FROM account WHERE kind = 'staff' ORDER BY created_at, id LIMIT 1;

-- name: LockOwnerCreation :exec
SELECT pg_advisory_xact_lock(hashtextextended('identity.owner_creation', 0));

-- name: InsertActivation :exec
INSERT INTO activation_token (id, account_id, token_hash, expires_at, used_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: GetActivationForUpdate :one
SELECT * FROM activation_token WHERE token_hash = $1 FOR UPDATE;

-- name: UpdateActivation :exec
UPDATE activation_token SET used_at = $2, updated_at = $3 WHERE id = $1;

-- name: DeleteActivations :exec
DELETE FROM activation_token WHERE account_id = $1;
