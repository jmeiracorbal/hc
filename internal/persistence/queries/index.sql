-- name: GetFile :one
SELECT * FROM files WHERE project_id = sqlc.arg(project_id) AND path = sqlc.arg(path);

-- name: FileByID :one
SELECT * FROM files WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: ListFiles :many
SELECT * FROM files WHERE project_id = sqlc.arg(project_id) ORDER BY path;

-- name: UpsertFile :one
INSERT INTO files (project_id, path, sha256, language, indexed_at, module)
VALUES (sqlc.arg(project_id), sqlc.arg(path), sqlc.arg(sha256), sqlc.narg(language), sqlc.arg(indexed_at), sqlc.arg(module))
ON CONFLICT(project_id, path) DO UPDATE SET
    sha256 = excluded.sha256,
    language = excluded.language,
    indexed_at = excluded.indexed_at,
    module = excluded.module
RETURNING id;

-- name: DeleteFileSymbols :exec
DELETE FROM symbols WHERE file_id = sqlc.arg(file_id);

-- name: DeleteFileEdges :exec
DELETE FROM edges WHERE from_file_id = sqlc.arg(file_id);

-- name: DeleteFile :execrows
DELETE FROM files WHERE project_id = sqlc.arg(project_id) AND path = sqlc.arg(path);

-- name: InsertSymbol :exec
INSERT INTO symbols (file_id, name, kind, line_start, line_end, signature, docstring, parent_name, canonical_id, column_start, column_end, parent_identity, receiver)
VALUES (sqlc.arg(file_id), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(line_start), sqlc.arg(line_end), sqlc.narg(signature), sqlc.narg(docstring), sqlc.narg(parent_name), sqlc.arg(canonical_id), sqlc.arg(column_start), sqlc.arg(column_end), sqlc.narg(parent_identity), sqlc.narg(receiver));

-- name: InsertEdge :exec
INSERT INTO edges (kind, from_symbol_id, to_symbol_id, to_name, to_qualifier, from_file_id, line, column_start, line_end, column_end, expression, target_kind, alias)
VALUES (sqlc.arg(kind), sqlc.narg(from_symbol_id), sqlc.narg(to_symbol_id), sqlc.arg(to_name), sqlc.narg(to_qualifier), sqlc.arg(from_file_id), sqlc.arg(line), sqlc.arg(column_start), sqlc.arg(line_end), sqlc.arg(column_end), sqlc.arg(expression), sqlc.arg(target_kind), sqlc.narg(alias));

-- name: SymbolsByFile :many
SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end, s.signature, s.docstring,
       s.parent_name, f.path, f.language, s.canonical_id, s.column_start, s.column_end,
       s.parent_identity, s.receiver, f.module
FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) AND s.file_id = sqlc.arg(file_id)
ORDER BY s.line_start;

-- name: ResetCallTargets :exec
UPDATE edges SET to_symbol_id = NULL
WHERE kind = sqlc.arg(kind) AND from_file_id IN (SELECT id FROM files WHERE project_id = sqlc.arg(project_id));

-- name: ListCallEdges :many
SELECT e.* FROM edges e JOIN files f ON f.id = e.from_file_id
WHERE f.project_id = sqlc.arg(project_id) AND e.kind = sqlc.arg(kind) AND e.target_kind = 'name';

-- name: SetCallTarget :exec
UPDATE edges SET to_symbol_id = sqlc.narg(to_symbol_id) WHERE id = sqlc.arg(id);

-- name: QualifiedTargetsInFile :many
SELECT s.id FROM symbols s
WHERE s.file_id = sqlc.arg(file_id) AND s.name = sqlc.arg(name) AND s.parent_name = sqlc.narg(qualifier) AND s.kind IN ('function','method','class','struct','type','interface','enum','trait') LIMIT 2;

-- name: QualifiedTargetsInProject :many
SELECT s.id FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) AND f.language = (SELECT source.language FROM files source WHERE source.id = sqlc.arg(source_file_id)) AND s.name = sqlc.arg(name) AND s.parent_name = sqlc.narg(qualifier) AND s.kind IN ('function','method','class','struct','type','interface','enum','trait') LIMIT 2;

-- name: TargetsInFile :many
SELECT s.id FROM symbols s
WHERE s.file_id = sqlc.arg(file_id) AND s.name = sqlc.arg(name) AND s.kind IN ('function','method','class','struct','type','interface','enum','trait') LIMIT 2;

-- name: TargetsInProject :many
SELECT s.id FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id) AND f.language = (SELECT source.language FROM files source WHERE source.id = sqlc.arg(source_file_id)) AND s.name = sqlc.arg(name) AND s.kind IN ('function','method','class','struct','type','interface','enum','trait') LIMIT 2;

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
  AND e.to_symbol_id IS NOT NULL
GROUP BY e.to_symbol_id, ts.name, tf.path ORDER BY fan_in DESC, ts.name LIMIT sqlc.arg(max_rows);
