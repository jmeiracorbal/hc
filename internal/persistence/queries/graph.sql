-- name: LookupExact :many
SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end, s.signature, s.docstring, s.parent_name, f.path, f.language, s.canonical_id, s.column_start, s.column_end, s.parent_identity, s.receiver, f.module, s.receiver_identity, s.exported FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.project_id = sqlc.arg(project_id) AND lower(s.name) = lower(sqlc.arg(name))
ORDER BY s.kind, f.path, s.line_start LIMIT 20;

-- name: GraphSymbol :many
SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end, s.signature, s.docstring, s.parent_name, f.path, f.language, s.canonical_id, s.column_start, s.column_end, s.parent_identity, s.receiver, f.module, s.receiver_identity, s.exported FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.project_id = sqlc.arg(project_id) AND (s.name = sqlc.arg(selector) OR s.canonical_id = sqlc.arg(selector)) AND s.kind <> 'import'
ORDER BY s.kind, f.path, s.line_start LIMIT 2;

-- name: LookupPrefix :many
SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end, s.signature, s.docstring, s.parent_name, f.path, f.language, s.canonical_id, s.column_start, s.column_end, s.parent_identity, s.receiver, f.module, s.receiver_identity, s.exported FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.project_id = sqlc.arg(project_id) AND lower(s.name) LIKE lower(sqlc.arg(name)) || '%'
ORDER BY s.kind, f.path, s.line_start LIMIT 20;

-- name: SymbolByID :one
SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end, s.signature, s.docstring, s.parent_name, f.path, f.language, s.canonical_id, s.column_start, s.column_end, s.parent_identity, s.receiver, f.module, s.receiver_identity, s.exported FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.project_id = sqlc.arg(project_id) AND s.id = sqlc.arg(id);

-- name: SymbolsInDirectory :many
SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end, s.signature, s.docstring, s.parent_name, f.path, f.language, s.canonical_id, s.column_start, s.column_end, s.parent_identity, s.receiver, f.module, s.receiver_identity, s.exported FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.project_id = sqlc.arg(project_id) AND (f.path = sqlc.arg(directory) OR f.path LIKE sqlc.arg(directory) || '/%')
ORDER BY f.path, s.line_start;

-- name: Callers :many
SELECT e.from_symbol_id AS symbol_id, fs.name AS symbol_name, f.path, e.line, fs.kind, e.column_start, fs.canonical_id
FROM edges e JOIN files f ON f.id = e.from_file_id LEFT JOIN symbols fs ON fs.id = e.from_symbol_id
WHERE e.kind = sqlc.arg(kind) AND f.project_id = sqlc.arg(project_id)
  AND e.to_symbol_id = sqlc.narg(symbol_id)
ORDER BY f.path, e.line, e.column_start, e.id LIMIT sqlc.arg(max_rows);

-- name: Callees :many
SELECT e.to_symbol_id AS symbol_id, e.expression, f.path, e.line, e.column_start,
       ts.kind, e.resolution, ts.name AS resolved_name, ts.canonical_id, tf.path AS declaration_path
FROM edges e JOIN files f ON f.id = e.from_file_id
LEFT JOIN symbols ts ON ts.id = e.to_symbol_id LEFT JOIN files tf ON tf.id = ts.file_id
WHERE e.kind = sqlc.arg(kind) AND e.from_symbol_id = sqlc.narg(symbol_id) AND f.project_id = sqlc.arg(project_id)
ORDER BY e.line, e.column_start, e.id LIMIT sqlc.arg(max_rows);

-- name: ImportsByFile :many
SELECT e.to_name, f.path, e.line, e.column_start, e.target_module, e.resolution
FROM edges e JOIN files f ON f.id = e.from_file_id
WHERE e.kind = sqlc.arg(kind) AND f.project_id = sqlc.arg(project_id)
  AND e.from_file_id = sqlc.arg(file_id)
ORDER BY e.line, e.column_start, e.id LIMIT sqlc.arg(max_rows);

-- name: Importers :many
SELECT e.to_name, f.path, e.line, e.column_start FROM edges e JOIN files f ON f.id = e.from_file_id
WHERE e.kind = sqlc.arg(kind) AND f.project_id = sqlc.arg(project_id)
  AND e.resolution = 'resolved' AND e.target_module = sqlc.narg(target_module)
ORDER BY f.path, e.line, e.column_start, e.id LIMIT sqlc.arg(max_rows);

-- name: FanIn :one
SELECT COUNT(*) FROM edges e JOIN files f ON f.id = e.from_file_id
WHERE e.kind = sqlc.arg(kind) AND f.project_id = sqlc.arg(project_id)
  AND e.to_symbol_id = sqlc.narg(symbol_id);

-- name: ResolvedFanOut :one
SELECT COUNT(*) FROM edges e JOIN files f ON f.id = e.from_file_id
WHERE f.project_id = sqlc.arg(project_id) AND e.kind = 'calls'
  AND e.from_symbol_id = sqlc.narg(symbol_id) AND e.resolution = 'resolved';

-- name: Children :many
SELECT s.name FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = sqlc.arg(project_id)
 AND (s.parent_identity = sqlc.narg(identity) OR s.receiver_identity = sqlc.narg(identity))
ORDER BY f.path, s.line_start, s.column_start LIMIT sqlc.arg(max_rows);
