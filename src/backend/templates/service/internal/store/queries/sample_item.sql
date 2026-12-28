-- name: InsertSampleItem :exec
INSERT INTO sample_item (id, name, version, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5);

-- name: GetSampleItem :one
SELECT * FROM sample_item WHERE id = $1;
