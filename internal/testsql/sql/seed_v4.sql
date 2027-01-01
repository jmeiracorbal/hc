CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
CREATE TABLE projects (
    id          TEXT PRIMARY KEY,
    root        TEXT NOT NULL UNIQUE,
    enrolled_at INTEGER NOT NULL
);
CREATE TABLE files (
    id          INTEGER PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    path        TEXT NOT NULL,
    sha256      TEXT NOT NULL,
    language    TEXT,
    indexed_at  INTEGER NOT NULL,
    UNIQUE(project_id, path)
);
CREATE TABLE symbols (
    id          INTEGER PRIMARY KEY,
    file_id     INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL,
    line_start  INTEGER NOT NULL,
    line_end    INTEGER NOT NULL,
    signature   TEXT,
    docstring   TEXT,
    parent_name TEXT
);
CREATE TABLE edges (
    id             INTEGER PRIMARY KEY,
    kind           TEXT NOT NULL,
    from_symbol_id INTEGER REFERENCES symbols(id) ON DELETE CASCADE,
    to_symbol_id   INTEGER REFERENCES symbols(id) ON DELETE SET NULL,
    to_name        TEXT NOT NULL,
    from_file_id   INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    line           INTEGER NOT NULL,
    UNIQUE(kind, from_symbol_id, to_name, from_file_id, line)
);
INSERT INTO meta (key, value) VALUES ('schema_version', '4');
INSERT INTO projects (id, root, enrolled_at) VALUES ('p1', '/tmp/p1', 1);
INSERT INTO files (id, project_id, path, sha256, language, indexed_at)
 VALUES (1, 'p1', 'a.py', 'sha', 'python', 1);
INSERT INTO symbols (id, file_id, name, kind, line_start, line_end)
 VALUES (1, 1, 'foo', 'function', 1, 2);
INSERT INTO edges (kind, from_symbol_id, to_name, from_file_id, line)
 VALUES ('calls', 1, 'bar', 1, 2);
