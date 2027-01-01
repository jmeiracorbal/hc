ALTER TABLE files ADD COLUMN module TEXT NOT NULL DEFAULT '';
ALTER TABLE symbols ADD COLUMN canonical_id TEXT NOT NULL DEFAULT '';
ALTER TABLE symbols ADD COLUMN column_start INTEGER NOT NULL DEFAULT 1;
ALTER TABLE symbols ADD COLUMN column_end INTEGER NOT NULL DEFAULT 1;
ALTER TABLE symbols ADD COLUMN parent_identity TEXT;
ALTER TABLE symbols ADD COLUMN receiver TEXT;
CREATE UNIQUE INDEX idx_symbols_canonical ON symbols(canonical_id);
DROP TABLE edges;
CREATE TABLE edges (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL,
    from_symbol_id INTEGER REFERENCES symbols(id) ON DELETE CASCADE,
    to_symbol_id INTEGER REFERENCES symbols(id) ON DELETE SET NULL,
    to_name TEXT NOT NULL,
    to_qualifier TEXT,
    from_file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    line INTEGER NOT NULL,
    column_start INTEGER NOT NULL,
    line_end INTEGER NOT NULL,
    column_end INTEGER NOT NULL,
    expression TEXT NOT NULL,
    target_kind TEXT NOT NULL,
    alias TEXT,
    UNIQUE(from_file_id, kind, line, column_start, line_end, column_end, to_name)
);
CREATE INDEX idx_edges_to ON edges(kind, to_symbol_id);
CREATE INDEX idx_edges_to_name ON edges(kind, to_name);
CREATE INDEX idx_edges_from ON edges(kind, from_symbol_id);
CREATE INDEX idx_edges_file ON edges(from_file_id);
