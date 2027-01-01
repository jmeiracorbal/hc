-- name: GetFile :one
SELECT * FROM files WHERE project_id = sqlc.arg(project_id) AND path = sqlc.arg(path);

-- name: ListFiles :many
SELECT * FROM files WHERE project_id = sqlc.arg(project_id) ORDER BY path;

-- name: UpsertFile :one
INSERT INTO files (project_id, path, sha256, language, indexed_at)
VALUES (sqlc.arg(project_id), sqlc.arg(path), sqlc.arg(sha256), sqlc.narg(language), sqlc.arg(indexed_at))
ON CONFLICT(project_id, path) DO UPDATE SET
    sha256 = excluded.sha256,
    language = excluded.language,
    indexed_at = excluded.indexed_at
RETURNING id;

-- name: DeleteFileSymbols :exec
DELETE FROM symbols WHERE file_id = sqlc.arg(file_id);

-- name: DeleteFileEdges :exec
DELETE FROM edges WHERE from_file_id = sqlc.arg(file_id);

-- name: DeleteFile :execrows
DELETE FROM files WHERE project_id = sqlc.arg(project_id) AND path = sqlc.arg(path);

-- name: InsertSymbol :exec
INSERT INTO symbols (file_id, name, kind, line_start, line_end, signature, docstring, parent_name)
VALUES (sqlc.arg(file_id), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(line_start), sqlc.arg(line_end), sqlc.narg(signature), sqlc.narg(docstring), sqlc.narg(parent_name));

-- name: InsertEdge :exec
INSERT INTO edges (kind, from_symbol_id, to_symbol_id, to_name, to_qualifier, from_file_id, line)
VALUES (sqlc.arg(kind), sqlc.narg(from_symbol_id), sqlc.narg(to_symbol_id), sqlc.arg(to_name), sqlc.narg(to_qualifier), sqlc.arg(from_file_id), sqlc.arg(line))
ON CONFLICT(kind, from_symbol_id, to_name, from_file_id, line) DO NOTHING;

-- name: SymbolsByFile :many
SELECT s.* FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) AND s.file_id = sqlc.arg(file_id)
ORDER BY s.line_start;

-- name: ResetCallTargets :exec
UPDATE edges SET to_symbol_id = NULL
WHERE kind = sqlc.arg(kind) AND from_file_id IN (SELECT id FROM files WHERE project_id = sqlc.arg(project_id));

-- name: ListCallEdges :many
SELECT e.* FROM edges e JOIN files f ON f.id = e.from_file_id
WHERE f.project_id = sqlc.arg(project_id) AND e.kind = sqlc.arg(kind);

-- name: SetCallTarget :exec
UPDATE edges SET to_symbol_id = sqlc.narg(to_symbol_id) WHERE id = sqlc.arg(id);

-- name: QualifiedTargetsInFile :many
SELECT s.id FROM symbols s
WHERE s.file_id = sqlc.arg(file_id) AND s.name = sqlc.arg(name) AND s.parent_name = sqlc.narg(qualifier) AND s.kind IN ('function','method','class') LIMIT 2;

-- name: QualifiedTargetsInProject :many
SELECT s.id FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) AND s.name = sqlc.arg(name) AND s.parent_name = sqlc.narg(qualifier) AND s.kind IN ('function','method','class') LIMIT 2;

-- name: TargetsInFile :many
SELECT s.id FROM symbols s
WHERE s.file_id = sqlc.arg(file_id) AND s.name = sqlc.arg(name) AND s.kind IN ('function','method','class') LIMIT 2;

-- name: TargetsInProject :many
SELECT s.id FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) AND s.name = sqlc.arg(name) AND s.kind IN ('function','method','class') LIMIT 2;

-- name: CountFiles :one
SELECT COUNT(*) FROM files WHERE project_id = sqlc.arg(project_id);

-- name: CountSymbols :one
SELECT COUNT(*) FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.project_id = sqlc.arg(project_id);

-- name: CountEdges :one
SELECT COUNT(*) FROM edges e JOIN files f ON f.id = e.from_file_id WHERE f.project_id = sqlc.arg(project_id);

-- name: CountCalls :one
SELECT COUNT(*) AS total, COUNT(e.to_symbol_id) AS resolved
FROM edges e JOIN files f ON f.id = e.from_file_id WHERE f.project_id = sqlc.arg(project_id) AND e.kind = sqlc.arg(kind);

-- name: CallsByLanguage :many
SELECT f.language, COUNT(*) AS total, COUNT(e.to_symbol_id) AS resolved
FROM edges e JOIN files f ON f.id = e.from_file_id WHERE f.project_id = sqlc.arg(project_id) AND e.kind = sqlc.arg(kind)
GROUP BY COALESCE(f.language, '');

-- name: SymbolsByKind :many
SELECT s.kind, COUNT(*) AS total FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) GROUP BY s.kind ORDER BY total DESC;

-- name: LastIndexed :one
SELECT indexed_at FROM files WHERE project_id = sqlc.arg(project_id) ORDER BY indexed_at DESC LIMIT 1;

-- name: Hotspots :many
SELECT e.to_name, tf.path, COUNT(*) AS fan_in
FROM edges e JOIN files ff ON ff.id = e.from_file_id
LEFT JOIN symbols ts ON ts.id = e.to_symbol_id LEFT JOIN files tf ON tf.id = ts.file_id
WHERE e.kind = sqlc.arg(kind) AND ff.project_id = sqlc.arg(project_id)
GROUP BY e.to_name ORDER BY fan_in DESC, e.to_name LIMIT sqlc.arg(max_rows);
