SELECT s.id, s.file_id, s.name, s.kind, s.line_start, s.line_end,
       COALESCE(s.signature, ''), COALESCE(s.docstring, ''), COALESCE(s.parent_name, ''),
       f.path, COALESCE(f.language, '')
FROM symbols s JOIN files f ON f.id = s.file_id
WHERE f.project_id = ? AND s.id IN (
    SELECT rowid FROM symbols_fts WHERE symbols_fts MATCH ?
)
ORDER BY f.path, s.line_start
LIMIT ?;
