-- name: InsertSampleItem :exec
INSERT INTO sample_item (id, name, version, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5);

-- name: GetSampleItem :one
SELECT * FROM sample_item WHERE id = $1;

-- name: ListSampleItemsForRead :many
SELECT id, name, created_at
FROM sample_item
ORDER BY name COLLATE "vi-x-icu", id;
