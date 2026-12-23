-- name: GetAttemptForUpdate :one
SELECT * FROM attempt_limit WHERE subject = $1 FOR UPDATE;

-- name: UpsertAttemptFailure :one
INSERT INTO attempt_limit AS al (id, subject, failure_count, last_failed_at, locked_until, created_at, updated_at)
VALUES ($1, $2, 1, $3, NULL, $3, $3)
ON CONFLICT (subject) DO UPDATE SET
    failure_count = CASE WHEN al.last_failed_at < $4 THEN 1 ELSE al.failure_count + 1 END,
    last_failed_at = $3,
    locked_until = NULL,
    updated_at = $3
RETURNING failure_count;

-- name: ReserveAttemptFailure :one
INSERT INTO attempt_limit AS al (id, subject, failure_count, last_failed_at, locked_until, created_at, updated_at)
VALUES ($1, $2, 1, $3, NULL, $3, $3)
ON CONFLICT (subject) DO UPDATE SET
    failure_count = CASE WHEN al.last_failed_at < $4 THEN 1 ELSE al.failure_count + 1 END,
    last_failed_at = $3,
    locked_until = NULL,
    updated_at = $3
WHERE al.locked_until IS NULL OR al.locked_until <= $3
RETURNING failure_count;

-- name: SetAttemptLockedUntil :exec
UPDATE attempt_limit SET locked_until = $2, updated_at = $3 WHERE subject = $1;

-- name: DeleteAttempt :exec
DELETE FROM attempt_limit WHERE subject = $1;

-- name: DeleteExpiredAttempts :exec
DELETE FROM attempt_limit AS d
WHERE d.id IN (
    SELECT a.id FROM attempt_limit AS a
    WHERE a.last_failed_at < $1 AND (a.locked_until IS NULL OR a.locked_until <= $2)
    ORDER BY a.last_failed_at
    FOR UPDATE SKIP LOCKED
    LIMIT $3
);
