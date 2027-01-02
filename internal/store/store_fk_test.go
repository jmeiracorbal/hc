package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/testsql"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hc.db")
	admin, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := "proj-test"
	root := t.TempDir()
	if err := admin.EnrollProject(id, root); err != nil {
		_ = admin.Close()
		t.Fatal(err)
	}
	if err := admin.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := OpenForProject(path, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func openTestWriter(t *testing.T) *indexWriter {
	t.Helper()
	st := openTestStore(t)
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return &indexWriter{projectQueries: projectQueries[*sql.Tx]{db: tx, projectID: st.projectID}}
}

func TestOpen_ForeignKeysEnabled(t *testing.T) {
	st := openTestStore(t)
	var on int
	if err := st.db.QueryRow(testsql.ForeignKeys).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != 1 {
		t.Fatalf("foreign_keys=%d want 1", on)
	}
}

func TestFK_RejectOrphanSymbol(t *testing.T) {
	st := openTestWriter(t)
	err := st.insertSymbols(999, []contract.Symbol{{
		Name: "ghost", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:1,ColumnEnd:2},
	}})
	if err == nil {
		t.Fatal("expected FK violation for orphan symbol")
	}
}

func TestFK_RejectOrphanEdge(t *testing.T) {
	st := openTestWriter(t)
	err := st.insertEdges([]EdgeInput{{
		Kind:       EdgeCalls,
		ToName:     "x",
		FromFileID: 999,
		Line:1, ColumnStart:1, LineEnd:1, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}})
	if err == nil {
		t.Fatal("expected FK violation for orphan edge")
	}
}

func TestFK_DeleteFileCascades(t *testing.T) {
	st := openTestWriter(t)
	fileID, err := st.upsertFile("a.py", "sha-a", "python", "a.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileID, []contract.Symbol{
		{Name: "foo", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	syms, err := st.SymbolsByFile(fileID)
	if err != nil || len(syms) != 1 {
		t.Fatalf("syms=%v err=%v", syms, err)
	}
	if err := st.insertEdges([]EdgeInput{{
		Kind:         EdgeCalls,
		FromSymbolID: sql.NullInt64{Int64: syms[0].ID, Valid: true},
		ToName:       "bar",
		FromFileID:   fileID,
		Line:2, ColumnStart:1, LineEnd:2, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := st.deleteFile("a.py"); err != nil {
		t.Fatal(err)
	}

	var nFiles, nSyms, nEdges, nFTS int
	if err := st.db.QueryRow(testsql.CountFiles).Scan(&nFiles); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(testsql.CountSymbols).Scan(&nSyms); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(testsql.CountEdges).Scan(&nEdges); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(testsql.CountFTS).Scan(&nFTS); err != nil {
		t.Fatal(err)
	}
	if nFiles != 0 || nSyms != 0 || nEdges != 0 || nFTS != 0 {
		t.Fatalf("after cascade files=%d symbols=%d edges=%d fts=%d", nFiles, nSyms, nEdges, nFTS)
	}
}

func TestFK_DeleteCalleeSetsNull(t *testing.T) {
	st := openTestWriter(t)
	callerFile, err := st.upsertFile("caller.py", "sha-c", "python", "caller.py")
	if err != nil {
		t.Fatal(err)
	}
	calleeFile, err := st.upsertFile("callee.py", "sha-t", "python", "callee.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(callerFile, []contract.Symbol{
		{Name: "caller", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(calleeFile, []contract.Symbol{
		{Name: "target", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	callers, _ := st.SymbolsByFile(callerFile)
	callees, _ := st.SymbolsByFile(calleeFile)
	if err := st.insertEdges([]EdgeInput{{
		Kind:         EdgeCalls,
		FromSymbolID: sql.NullInt64{Int64: callers[0].ID, Valid: true},
		ToSymbolID:   sql.NullInt64{Int64: callees[0].ID, Valid: true},
		ToName:       "target",
		FromFileID:   callerFile,
		Line:2, ColumnStart:1, LineEnd:2, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := st.deleteFileSymbols(calleeFile); err != nil {
		t.Fatal(err)
	}

	var toID sql.NullInt64
	var toName string
	err = st.db.QueryRow(testsql.EdgeTargetAndName, EdgeCalls).
		Scan(&toID, &toName)
	if err != nil {
		t.Fatal(err)
	}
	if toID.Valid {
		t.Fatalf("to_symbol_id still set: %v", toID.Int64)
	}
	if toName != "target" {
		t.Fatalf("to_name=%q want target", toName)
	}
}

func TestFK_DeleteSymbolCleansFTS(t *testing.T) {
	st := openTestWriter(t)
	fileID, err := st.upsertFile("b.py", "sha-b", "python", "b.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileID, []contract.Symbol{
		{Name: "keepme", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:1,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	var ftsBefore int
	if err := st.db.QueryRow(testsql.CountFTS).Scan(&ftsBefore); err != nil {
		t.Fatal(err)
	}
	if ftsBefore != 1 {
		t.Fatalf("fts before=%d want 1", ftsBefore)
	}

	if err := st.deleteFileSymbols(fileID); err != nil {
		t.Fatal(err)
	}
	var ftsAfter int
	if err := st.db.QueryRow(testsql.CountFTS).Scan(&ftsAfter); err != nil {
		t.Fatal(err)
	}
	if ftsAfter != 0 {
		t.Fatalf("fts after=%d want 0", ftsAfter)
	}
}

func TestOpenForProject_NotEnrolled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	admin, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = OpenForProject(path, "missing")
	if !errors.Is(err, ErrProjectNotEnrolled) {
		t.Fatalf("err=%v want ErrProjectNotEnrolled", err)
	}
}

func TestTwoProjectIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	admin, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.EnrollProject("p1", "/root/p1"); err != nil {
		t.Fatal(err)
	}
	if err := admin.EnrollProject("p2", "/root/p2"); err != nil {
		t.Fatal(err)
	}
	if err := admin.Close(); err != nil {
		t.Fatal(err)
	}

	s1, err := OpenForProject(path, "p1")
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	s2, err := OpenForProject(path, "p2")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	if err := s1.ApplyIndex(IndexSnapshot{}, []FileUpdate{{Path: "a.py", SHA256: "sha-1", Language: "python",Parsed:contract.ParseResult{Version:contract.Version,Module:"a"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s2.ApplyIndex(IndexSnapshot{}, []FileUpdate{{
		Path: "b.py", SHA256: "sha-2", Language: "python",
		Parsed: contract.ParseResult{Version:contract.Version,Module:"b",
			Symbols: []contract.Symbol{
				{Name: "only_p2", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}},
			},
			Refs: []contract.Ref{
				{Kind:contract.RefCalls,FromID:(contract.Symbol{Name:"only_p2",Kind:"function",Range:contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}}).LocalID(),ToName:"private_target",Range:contract.Range{LineStart:2,ColumnStart:1,LineEnd:2,ColumnEnd:2},TargetKind:contract.TargetName,Expression:"private_target"},
				{Kind:contract.RefImports,ToName:"private_module",Range:contract.Range{LineStart:4,ColumnStart:1,LineEnd:4,ColumnEnd:2},TargetKind:contract.TargetModule,Expression:"private_module"},
			},
		},
	}}, nil); err != nil {
		t.Fatal(err)
	}

	st1, err := s1.Stats()
	if err != nil {
		t.Fatal(err)
	}
	st2, err := s2.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st1.Files != 1 || st1.Symbols != 0 {
		t.Fatalf("p1 stats=%+v", st1)
	}
	if st2.Files != 1 || st2.Symbols != 1 {
		t.Fatalf("p2 stats=%+v", st2)
	}

	hit, err := s1.LookupSymbol("only_p2")
	if err != nil {
		t.Fatal(err)
	}
	if len(hit) != 0 {
		t.Fatalf("p1 must not see p2 symbols: %+v", hit)
	}
	hit2, err := s2.LookupSymbol("only_p2")
	if err != nil {
		t.Fatal(err)
	}
	if len(hit2) != 1 {
		t.Fatalf("p2 lookup=%+v", hit2)
	}
	sym := hit2[0]
	if hit,err:=s1.Explore(sym.CanonicalID);err!=nil||hit!=nil{t.Fatalf("cross-project identity=%v err=%v",hit,err)}
	if rows, err := s1.SymbolsByFile(sym.FileID); err != nil || len(rows) != 0 {
		t.Fatalf("cross-project file symbols=%v err=%v", rows, err)
	}
	if names, err := s1.CallOccurrences(sym.ID, 10); err != nil || len(names) != 0 {
		t.Fatalf("cross-project callees=%v err=%v", names, err)
	}
	if imports, err := s1.importsOfFile(sym.FileID); err != nil || len(imports) != 0 {
		t.Fatalf("cross-project imports=%v err=%v", imports, err)
	}
	if names, err := s2.CallOccurrences(sym.ID, 10); err != nil || len(names) != 1 || names[0].SymbolName != "private_target" || names[0].Resolution!=contract.Unresolved {
		t.Fatalf("own project callees=%v err=%v", names, err)
	}
	if hits, err := s1.FTSSearch("only_p2", 10); err != nil || len(hits) != 0 {
		t.Fatalf("cross-project FTS hits=%v err=%v", hits, err)
	}
	if hits, err := s2.FTSSearch("only_p2", 10); err != nil || len(hits) != 1 {
		t.Fatalf("own project FTS hits=%v err=%v", hits, err)
	}
}

func TestProjectRepositoryDeleteIsAtomic(t *testing.T) {
	st := openTestStore(t)
	if err := st.ApplyIndex(IndexSnapshot{}, []FileUpdate{sourceUpdate("a.py", "hash", "keepme")}, nil); err != nil {
		t.Fatal(err)
	}
	var seq int
	var name, path string
	if err := st.db.QueryRow(testsql.DatabaseList).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	admin, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := st.db.Exec(testsql.RejectDelete); err != nil {
		t.Fatal(err)
	}
	if err := admin.DeleteProject(st.ProjectID()); err == nil {
		t.Fatal("expected failed cascade")
	}
	if hits, err := st.FTSSearch("keepme", 10); err != nil || len(hits) != 1 {
		t.Fatalf("failed deletion lost FTS state: %v, %v", hits, err)
	}
	if _, err := st.Snapshot(); err != nil {
		t.Fatalf("failed deletion removed enrollment: %v", err)
	}
	if _, err := st.db.Exec(testsql.DropRejectDelete); err != nil {
		t.Fatal(err)
	}
	if err := admin.DeleteProject(st.ProjectID()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Snapshot(); !errors.Is(err, ErrProjectNotEnrolled) {
		t.Fatalf("expected deleted project, got %v", err)
	}
	var n int
	if err := st.db.QueryRow(testsql.CountFTS).Scan(&n); err != nil || n != 0 {
		t.Fatalf("FTS rows=%d err=%v", n, err)
	}
}
