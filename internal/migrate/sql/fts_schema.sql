CREATE VIRTUAL TABLE IF NOT EXISTS symbols_fts USING fts5(
    name, kind, signature, docstring,
    tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS symbols_ad_fts
AFTER DELETE ON symbols BEGIN
    DELETE FROM symbols_fts WHERE rowid = OLD.id;
END;
