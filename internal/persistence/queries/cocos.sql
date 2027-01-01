-- name: UpsertCoco :exec
INSERT INTO cocos (id, language, version, priority, contract, wasm_path, manifest_path, installed_at)
VALUES (sqlc.arg(id), sqlc.arg(language), sqlc.arg(version), sqlc.arg(priority), sqlc.arg(contract), sqlc.arg(wasm_path), sqlc.arg(manifest_path), sqlc.arg(installed_at))
ON CONFLICT(id) DO UPDATE SET
    language = excluded.language,
    version = excluded.version,
    priority = excluded.priority,
    contract = excluded.contract,
    wasm_path = excluded.wasm_path,
    manifest_path = excluded.manifest_path,
    installed_at = excluded.installed_at;

-- name: GetCoco :one
SELECT * FROM cocos WHERE id = sqlc.arg(id);

-- name: ListCocos :many
SELECT * FROM cocos ORDER BY id;

-- name: CocosByLanguage :many
SELECT * FROM cocos WHERE language = sqlc.arg(language) ORDER BY id;

-- name: DeleteCoco :execrows
DELETE FROM cocos WHERE id = sqlc.arg(id);
