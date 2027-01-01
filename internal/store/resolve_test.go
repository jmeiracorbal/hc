package store

import (
	"database/sql"
	"testing"

	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/testsql"
)

func TestResolveAllEdges_SameFilePreference(t *testing.T) {
	st := openTestWriter(t)

	fileA, err := st.upsertFile("a.py", "sha-a", "python", "a.py")
	if err != nil {
		t.Fatal(err)
	}
	fileB, err := st.upsertFile("b.py", "sha-b", "python", "b.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileA, []contract.Symbol{
		{Name: "caller", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}},
		{Name: "normalize", Kind: "function", Range: contract.Range{LineStart:5,ColumnStart:1,LineEnd:6,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileB, []contract.Symbol{
		{Name: "normalize", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}

	symsA, err := st.SymbolsByFile(fileA)
	if err != nil {
		t.Fatal(err)
	}
	var callerID, normalizeAID int64
	for _, s := range symsA {
		switch s.Name {
		case "caller":
			callerID = s.ID
		case "normalize":
			normalizeAID = s.ID
		}
	}
	if callerID == 0 || normalizeAID == 0 {
		t.Fatalf("missing symbols in A: %+v", symsA)
	}

	if err := st.insertEdges([]EdgeInput{{
		Kind:         EdgeCalls,
		FromSymbolID: sql.NullInt64{Int64: callerID, Valid: true},
		ToName:       "normalize",
		FromFileID:   fileA,
		Line:2, ColumnStart:1, LineEnd:2, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := st.resolveAllEdges(); err != nil {
		t.Fatal(err)
	}

	var toID sql.NullInt64
	err = st.db.QueryRow(
		testsql.EdgeTarget,
		EdgeCalls, fileA, "normalize",
	).Scan(&toID)
	if err != nil {
		t.Fatal(err)
	}
	if !toID.Valid {
		t.Fatal("to_symbol_id NULL; want A's normalize")
	}
	if toID.Int64 != normalizeAID {
		t.Fatalf("to_symbol_id=%d want A's normalize=%d", toID.Int64, normalizeAID)
	}
}

func TestResolveAllEdges_AmbiguousProjectWide(t *testing.T) {
	st := openTestWriter(t)

	fileA, err := st.upsertFile("a.py", "sha-a", "python", "a.py")
	if err != nil {
		t.Fatal(err)
	}
	fileB, err := st.upsertFile("b.py", "sha-b", "python", "b.py")
	if err != nil {
		t.Fatal(err)
	}
	fileC, err := st.upsertFile("c.py", "sha-c", "python", "c.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileA, []contract.Symbol{
		{Name: "foo", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileB, []contract.Symbol{
		{Name: "foo", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileC, []contract.Symbol{
		{Name: "caller", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}

	symsC, err := st.SymbolsByFile(fileC)
	if err != nil || len(symsC) != 1 {
		t.Fatalf("symsC=%v err=%v", symsC, err)
	}

	if err := st.insertEdges([]EdgeInput{{
		Kind:         EdgeCalls,
		FromSymbolID: sql.NullInt64{Int64: symsC[0].ID, Valid: true},
		ToName:       "foo",
		FromFileID:   fileC,
		Line:2, ColumnStart:1, LineEnd:2, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := st.resolveAllEdges(); err != nil {
		t.Fatal(err)
	}

	var toID sql.NullInt64
	err = st.db.QueryRow(
		testsql.EdgeTarget,
		EdgeCalls, fileC, "foo",
	).Scan(&toID)
	if err != nil {
		t.Fatal(err)
	}
	if toID.Valid {
		t.Fatalf("to_symbol_id=%d; want NULL (ambiguous project-wide)", toID.Int64)
	}
}

func TestResolveAllEdges_QualifierDisambiguates(t *testing.T) {
	st := openTestWriter(t)

	fileID, err := st.upsertFile("ab.py", "sha-ab", "python", "ab.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileID, []contract.Symbol{
		{Name: "A", Kind: "class", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:8,ColumnEnd:2}},
		{Name: "run", Kind: "method", Range: contract.Range{LineStart:2,ColumnStart:1,LineEnd:3,ColumnEnd:2}, Receiver: "A"},
		{Name: "m", Kind: "method", Range: contract.Range{LineStart:4,ColumnStart:1,LineEnd:6,ColumnEnd:2}, Receiver: "A"},
		{Name: "B", Kind: "class", Range: contract.Range{LineStart:9,ColumnStart:1,LineEnd:12,ColumnEnd:2}},
		{Name: "run", Kind: "method", Range: contract.Range{LineStart:10,ColumnStart:1,LineEnd:11,ColumnEnd:2}, Receiver: "B"},
	}); err != nil {
		t.Fatal(err)
	}

	syms, err := st.SymbolsByFile(fileID)
	if err != nil {
		t.Fatal(err)
	}
	var mID, runAID, runBID int64
	for _, s := range syms {
		switch {
		case s.Name == "m" && s.ParentName == "A":
			mID = s.ID
		case s.Name == "run" && s.ParentName == "A":
			runAID = s.ID
		case s.Name == "run" && s.ParentName == "B":
			runBID = s.ID
		}
	}
	if mID == 0 || runAID == 0 || runBID == 0 {
		t.Fatalf("missing symbols: %+v", syms)
	}

	if err := st.insertEdges([]EdgeInput{{
		Kind:         EdgeCalls,
		FromSymbolID: sql.NullInt64{Int64: mID, Valid: true},
		ToName:       "run",
		ToQualifier:  "A",
		FromFileID:   fileID,
		Line:5, ColumnStart:1, LineEnd:5, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := st.resolveAllEdges(); err != nil {
		t.Fatal(err)
	}

	var toID sql.NullInt64
	err = st.db.QueryRow(
		testsql.EdgeTarget,
		EdgeCalls, fileID, "run",
	).Scan(&toID)
	if err != nil {
		t.Fatal(err)
	}
	if !toID.Valid {
		t.Fatal("to_symbol_id NULL; want A's run")
	}
	if toID.Int64 != runAID {
		t.Fatalf("to_symbol_id=%d want A's run=%d (not B=%d)", toID.Int64, runAID, runBID)
	}
}

func TestResolveAllEdges_AmbiguousBareNameNULL(t *testing.T) {
	st := openTestWriter(t)

	fileID, err := st.upsertFile("ab.py", "sha-ab", "python", "ab.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(fileID, []contract.Symbol{
		{Name: "A", Kind: "class", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:4,ColumnEnd:2}},
		{Name: "run", Kind: "method", Range: contract.Range{LineStart:2,ColumnStart:1,LineEnd:3,ColumnEnd:2}, Receiver: "A"},
		{Name: "B", Kind: "class", Range: contract.Range{LineStart:5,ColumnStart:1,LineEnd:8,ColumnEnd:2}},
		{Name: "run", Kind: "method", Range: contract.Range{LineStart:6,ColumnStart:1,LineEnd:7,ColumnEnd:2}, Receiver: "B"},
		{Name: "caller", Kind: "function", Range: contract.Range{LineStart:9,ColumnStart:1,LineEnd:11,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}

	syms, err := st.SymbolsByFile(fileID)
	if err != nil {
		t.Fatal(err)
	}
	var callerID int64
	for _, s := range syms {
		if s.Name == "caller" {
			callerID = s.ID
		}
	}
	if callerID == 0 {
		t.Fatalf("missing caller: %+v", syms)
	}

	if err := st.insertEdges([]EdgeInput{{
		Kind:         EdgeCalls,
		FromSymbolID: sql.NullInt64{Int64: callerID, Valid: true},
		ToName:       "run",
		FromFileID:   fileID,
		Line:10, ColumnStart:1, LineEnd:10, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
	}}); err != nil {
		t.Fatal(err)
	}

	if err := st.resolveAllEdges(); err != nil {
		t.Fatal(err)
	}

	var toID sql.NullInt64
	err = st.db.QueryRow(
		testsql.EdgeTarget,
		EdgeCalls, fileID, "run",
	).Scan(&toID)
	if err != nil {
		t.Fatal(err)
	}
	if toID.Valid {
		t.Fatalf("to_symbol_id=%d; want NULL (ambiguous bare name)", toID.Int64)
	}
}

func TestStats_CallsByLanguage(t *testing.T) {
	st := openTestWriter(t)

	pyFile, err := st.upsertFile("a.py", "sha-py", "python", "a.py")
	if err != nil {
		t.Fatal(err)
	}
	goFile, err := st.upsertFile("a.go", "sha-go", "go", "a.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(pyFile, []contract.Symbol{
		{Name: "py_fn", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
		{Name: "target", Kind: "function", Range: contract.Range{LineStart:3,ColumnStart:1,LineEnd:4,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.insertSymbols(goFile, []contract.Symbol{
		{Name: "GoFn", Kind: "function", Range: contract.Range{LineStart:1,ColumnStart:1,LineEnd:2,ColumnEnd:2}},
	}); err != nil {
		t.Fatal(err)
	}
	symsPy, err := st.SymbolsByFile(pyFile)
	if err != nil {
		t.Fatal(err)
	}
	var pyCaller, targetID int64
	for _, s := range symsPy {
		switch s.Name {
		case "py_fn":
			pyCaller = s.ID
		case "target":
			targetID = s.ID
		}
	}
	symsGo, err := st.SymbolsByFile(goFile)
	if err != nil || len(symsGo) != 1 {
		t.Fatalf("go syms=%v err=%v", symsGo, err)
	}

	if err := st.insertEdges([]EdgeInput{
		{
			Kind: EdgeCalls, FromSymbolID: sql.NullInt64{Int64: pyCaller, Valid: true},
			ToName: "target", FromFileID: pyFile, Line:1, ColumnStart:1, LineEnd:1, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
		},
		{
			Kind: EdgeCalls, FromSymbolID: sql.NullInt64{Int64: pyCaller, Valid: true},
			ToName: "missing", FromFileID: pyFile, Line:2, ColumnStart:1, LineEnd:2, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
		},
		{
			Kind: EdgeCalls, FromSymbolID: sql.NullInt64{Int64: symsGo[0].ID, Valid: true},
			ToName: "nowhere", FromFileID: goFile, Line:1, ColumnStart:1, LineEnd:1, ColumnEnd:2, TargetKind:contract.TargetName, Expression:"test call",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.resolveAllEdges(); err != nil {
		t.Fatal(err)
	}

	stats, err := st.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.CallsByLanguage) == 0 {
		t.Fatal("CallsByLanguage empty")
	}
	byLang := map[string]LangCallStats{}
	for _, lc := range stats.CallsByLanguage {
		byLang[lc.Language] = lc
	}
	py, ok := byLang["python"]
	if !ok {
		t.Fatalf("missing python stats: %+v", stats.CallsByLanguage)
	}
	if py.Total != 2 || py.Resolved != 1 {
		t.Fatalf("python stats=%+v want total=2 resolved=1 (target id=%d)", py, targetID)
	}
	goStats, ok := byLang["go"]
	if !ok {
		t.Fatalf("missing go stats: %+v", stats.CallsByLanguage)
	}
	if goStats.Total != 1 || goStats.Resolved != 0 {
		t.Fatalf("go stats=%+v want total=1 resolved=0", goStats)
	}
	// unresolved desc: go (1) before python (1) → tie → language asc: go < python
	if stats.CallsByLanguage[0].Language != "go" {
		t.Fatalf("sort want go first (unresolved tie → lang asc), got %+v", stats.CallsByLanguage)
	}
}
