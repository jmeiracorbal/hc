package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/jmeiracorbal/hc/internal/parsers"
)

func sourceUpdate(path, hash, name string, refs ...parsers.Ref) FileUpdate {
	return FileUpdate{
		Path: path, SHA256: hash, Language: "python",
		Parsed: parsers.ParseResult{
			Symbols: []parsers.Symbol{{Name: name, Kind: "function", LineStart: 1, LineEnd: 3}},
			Refs: refs,
		},
	}
}

func TestApplyIndexRollsBackOnWriteFailure(t *testing.T) {
	st := openTestStore(t)
	initial := []FileUpdate{
		sourceUpdate("caller.py", "old-caller", "caller", parsers.Ref{
			Kind: parsers.RefCalls, FromName: "caller", ToName: "target", Line: 2,
		}),
		sourceUpdate("target.py", "old-target", "target"),
	}
	if err := st.ApplyIndex(nil, initial, nil); err != nil {
		t.Fatal(err)
	}
	before, err := st.AllFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, trigger string
	}{
		{"symbol", "CREATE TRIGGER reject_update BEFORE INSERT ON symbols WHEN NEW.name = 'rejected' BEGIN SELECT RAISE(ABORT, 'injected symbol failure'); END"},
		{"resolution", "CREATE TRIGGER reject_update BEFORE UPDATE OF to_symbol_id ON edges BEGIN SELECT RAISE(ABORT, 'injected resolution failure'); END"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := st.db.Exec(tc.trigger); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := st.db.Exec("DROP TRIGGER reject_update"); err != nil {
					t.Error(err)
				}
			}()
			updates := []FileUpdate{
				sourceUpdate("caller.py", "new-caller", "replacement", parsers.Ref{
					Kind: parsers.RefCalls, FromName: "replacement", ToName: "rejected", Line: 2,
				}),
				sourceUpdate("new.py", "new-hash", "rejected"),
			}
			if err := st.ApplyIndex(before, updates, []string{"target.py"}); err == nil {
				t.Fatal("expected write failure")
			}
			after, err := st.AllFiles()
			if err != nil || !slices.Equal(before, after) {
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
	if err := st.ApplyIndex(nil, []FileUpdate{sourceUpdate("a.py", "old", "old")}, nil); err != nil {
		t.Fatal(err)
	}
	var seq int
	var name, path string
	if err := st.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	second, err := OpenForProject(path, st.projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	snapshot, err := st.AllFiles()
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
