-- name: EnrollProject :exec
INSERT INTO projects (id, root, enrolled_at)
VALUES (sqlc.arg(id), sqlc.arg(root), sqlc.arg(enrolled_at))
ON CONFLICT(id) DO UPDATE SET root = excluded.root;

-- name: DeleteProject :exec
DELETE FROM projects WHERE id = sqlc.arg(id);

-- name: IndexRevision :one
SELECT index_revision FROM projects WHERE id = sqlc.arg(id);

-- name: PublishRevision :exec
UPDATE projects SET index_revision = sqlc.arg(revision) WHERE id = sqlc.arg(id);

-- name: CountProjects :one
SELECT COUNT(*) FROM projects;

-- name: GlobalCallCounts :one
SELECT COUNT(*) AS total, COUNT(to_symbol_id) AS resolved FROM edges WHERE kind = sqlc.arg(kind);
