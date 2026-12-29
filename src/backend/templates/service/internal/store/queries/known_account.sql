-- name: UpsertKnownAccount :exec
INSERT INTO known_account (id, kind, registered_at, created_at, updated_at)
VALUES ($1, $2, $3, now(), now())
ON CONFLICT (id) DO UPDATE
SET kind = EXCLUDED.kind,
    registered_at = EXCLUDED.registered_at,
    updated_at = now();
