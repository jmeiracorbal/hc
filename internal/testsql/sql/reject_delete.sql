CREATE TRIGGER reject_delete BEFORE DELETE ON symbols BEGIN SELECT RAISE(ABORT, 'injected delete failure'); END;
