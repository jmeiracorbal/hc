CREATE TRIGGER reject_update BEFORE INSERT ON symbols WHEN NEW.name = 'rejected' BEGIN SELECT RAISE(ABORT, 'injected symbol failure'); END;
