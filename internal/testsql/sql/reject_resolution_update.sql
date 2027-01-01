CREATE TRIGGER reject_update BEFORE UPDATE OF to_symbol_id ON edges BEGIN SELECT RAISE(ABORT, 'injected resolution failure'); END;
