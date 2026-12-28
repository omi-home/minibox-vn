-- name: InsertTOTPCredentialIfAbsent :exec
INSERT INTO totp_credential (id, account_id, secret_ciphertext, confirmed_at, last_used_step, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (account_id) DO NOTHING;

-- name: GetTOTPCredentialForUpdate :one
SELECT * FROM totp_credential WHERE account_id = $1 FOR UPDATE;

-- name: MFAEnabled :one
SELECT EXISTS (SELECT 1 FROM totp_credential WHERE account_id = $1 AND confirmed_at IS NOT NULL);

-- name: UpdateTOTPCredential :exec
UPDATE totp_credential
SET secret_ciphertext = $2, confirmed_at = $3, last_used_step = $4, updated_at = $5
WHERE id = $1;

-- name: DeleteRecoveryCodes :exec
DELETE FROM recovery_code WHERE account_id = $1;

-- name: InsertRecoveryCode :exec
INSERT INTO recovery_code (id, account_id, code_hash, used_at, created_at, updated_at)
VALUES ($1, $2, $3, NULL, $4, $4);

-- name: MarkRecoveryCodeUsed :execrows
UPDATE recovery_code SET used_at = $2, updated_at = $2
WHERE account_id = $1 AND code_hash = $3 AND used_at IS NULL;

-- name: DeleteTOTPCredential :exec
DELETE FROM totp_credential WHERE account_id = $1;
