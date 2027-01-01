-- name: ReadSchemaVersion :one
SELECT value FROM meta WHERE key = sqlc.arg(key);

-- name: SetSchemaVersion :exec
INSERT INTO meta (key, value) VALUES (sqlc.arg(key), sqlc.arg(value)) ON CONFLICT(key) DO UPDATE SET value = excluded.value;
