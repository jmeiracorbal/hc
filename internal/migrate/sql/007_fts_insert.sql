CREATE TRIGGER symbols_ai_fts
AFTER INSERT ON symbols BEGIN
    INSERT INTO symbols_fts (rowid, name, kind, signature, docstring)
    VALUES (NEW.id, NEW.name, NEW.kind, COALESCE(NEW.signature, ''), COALESCE(NEW.docstring, ''));
END;
