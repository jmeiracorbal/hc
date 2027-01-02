package store

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/testsql"
)

func sourceUpdate(path, hash, name string, refs ...contract.Ref) FileUpdate {
	sym:=contract.Symbol{Name:name,Kind:"function",Range:contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}}
	for i:=range refs{refs[i].FromID=sym.LocalID()}
	return FileUpdate{Path:path,SHA256:hash,Language:"python",Parsed:contract.ParseResult{
		Version:contract.Version,Module:strings.TrimSuffix(path,".py"),Symbols:[]contract.Symbol{sym},Refs:refs,
	}}
}

func TestApplyIndexRollsBackOnWriteFailure(t *testing.T) {
	st := openTestStore(t)
	initial := []FileUpdate{
		sourceUpdate("caller.py", "old-caller", "caller", contract.Ref{
			Kind:contract.RefCalls,ToName:"target",Range:contract.Range{LineStart:2,ColumnStart:1,LineEnd:2,ColumnEnd:2},TargetKind:contract.TargetName,Expression:"target",
		},contract.Ref{Kind:contract.RefImports,TargetKind:contract.TargetModule,ToName:"target",ToQualifier:"target",Expression:"from target import target",Range:contract.Range{LineStart:1,ColumnStart:1,LineEnd:1,ColumnEnd:2}}),
		sourceUpdate("target.py", "old-target", "target"),
	}
	if err := st.ApplyIndex(IndexSnapshot{}, initial, nil); err != nil {
		t.Fatal(err)
	}
	before, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, trigger string
	}{
		{"symbol", testsql.RejectSymbolUpdate},
		{"resolution", testsql.RejectResolutionUpdate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := st.db.Exec(tc.trigger); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := st.db.Exec(testsql.DropRejectUpdate); err != nil {
					t.Error(err)
				}
			}()
			updates := []FileUpdate{
				sourceUpdate("caller.py", "new-caller", "replacement", contract.Ref{
					Kind:contract.RefCalls,ToName:"rejected",Range:contract.Range{LineStart:2,ColumnStart:1,LineEnd:2,ColumnEnd:2},TargetKind:contract.TargetName,Expression:"rejected",
				}),
				sourceUpdate("new.py", "new-hash", "rejected"),
			}
			if err := st.ApplyIndex(before, updates, []string{"target.py"}); err == nil {
				t.Fatal("expected write failure")
			}
			after, err := st.Snapshot()
			if err != nil || before.Revision != after.Revision || !slices.Equal(before.Files, after.Files) {
				t.Fatalf("metadata changed: %v, %v", after, err)
			}
			hits, err := st.FTSSearch("caller", 20)
			if err != nil || len(hits) != 1 {
				t.Fatalf("FTS not restored: %v, %v", hits, err)
			}
			hits, err = st.FTSSearch("replacement", 20)
			if err != nil || len(hits) != 0 {
				t.Fatalf("partial FTS publication: %v, %v", hits, err)
			}
			graph, err := st.Explore("caller")
			if err != nil || graph == nil || len(graph.Callees) != 1 || graph.Callees[0].SymbolID == 0 {
				t.Fatalf("graph not restored: %v, %v", graph, err)
			}
		})
	}
	if err := st.ApplyIndex(before, []FileUpdate{sourceUpdate("caller.py", "new-caller", "replacement")}, []string{"target.py"}); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	after, err := st.AllFiles()
	if err != nil || len(after) != 1 || after[0].SHA256 != "new-caller" {
		t.Fatalf("retry did not publish: %v, %v", after, err)
	}
}

func TestApplyIndexRejectsStaleConcurrentScan(t *testing.T) {
	st := openTestStore(t)
	if err := st.ApplyIndex(IndexSnapshot{}, []FileUpdate{sourceUpdate("a.py", "old", "old")}, nil); err != nil {
		t.Fatal(err)
	}
	var seq int
	var name, path string
	if err := st.db.QueryRow(testsql.DatabaseList).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	second, err := OpenForProject(path, st.projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	snapshot, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := second.ApplyIndex(snapshot, []FileUpdate{sourceUpdate("a.py", "new", "newer")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyIndex(snapshot, []FileUpdate{sourceUpdate("a.py", "stale", "stale")}, nil); !errors.Is(err, ErrIndexChanged) {
		t.Fatalf("expected stale snapshot rejection, got %v", err)
	}
	files, err := st.AllFiles()
	if err != nil || len(files) != 1 || files[0].SHA256 != "new" {
		t.Fatalf("newer snapshot overwritten: %v, %v", files, err)
	}
}

func TestApplyIndexRejectsStaleScanAfterSameHashPublication(t *testing.T) {
	st := openTestStore(t)
	update := sourceUpdate("a.py", "same-hash", "original")
	if err := st.ApplyIndex(IndexSnapshot{}, []FileUpdate{update}, nil); err != nil {
		t.Fatal(err)
	}
	before, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// A forced rebuild can publish the same file hash within the same second.
	if err := st.ApplyIndex(before, []FileUpdate{update}, nil); err != nil {
		t.Fatal(err)
	}
	after, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if before.Revision == after.Revision {
		t.Fatal("publication did not change revision")
	}
	if err := st.ApplyIndex(before, []FileUpdate{sourceUpdate("a.py", "stale", "stale")}, nil); !errors.Is(err, ErrIndexChanged) {
		t.Fatalf("expected stale snapshot rejection, got %v", err)
	}
	if err := st.ApplyIndex(after, nil, nil); err != nil {
		t.Fatal(err)
	}
	unchanged, err := st.Snapshot()
	if err != nil || unchanged.Revision != after.Revision {
		t.Fatalf("no-op changed revision: %v, %v", unchanged, err)
	}
}

func TestApplyIndexRejectsInvalidReference(t *testing.T) {
	st := openTestStore(t)
	update := sourceUpdate("a.py", "hash", "caller", contract.Ref{
		Kind:"invalid",ToName:"target",Range:contract.Range{LineStart:2,ColumnStart:1,LineEnd:2,ColumnEnd:2},TargetKind:contract.TargetName,Expression:"target",
	})
	if err := st.ApplyIndex(IndexSnapshot{}, []FileUpdate{update}, nil); err == nil {
		t.Fatal("expected invalid reference error")
	}
	snapshot, err := st.Snapshot()
	if err != nil || len(snapshot.Files) != 0 || snapshot.Revision != "" {
		t.Fatalf("invalid result was published: %v, %v", snapshot, err)
	}
}
