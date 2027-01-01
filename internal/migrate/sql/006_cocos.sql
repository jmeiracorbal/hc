CREATE TABLE IF NOT EXISTS cocos (
    id            TEXT PRIMARY KEY NOT NULL,
    language      TEXT NOT NULL,
    version       TEXT NOT NULL,
    priority      INTEGER NOT NULL,
    contract      TEXT NOT NULL,
    wasm_path     TEXT NOT NULL,
    manifest_path TEXT NOT NULL,
    installed_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cocos_language ON cocos(language);
