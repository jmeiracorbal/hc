package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

const maxGraphList = 20

// Explore returns structural neighborhood for the first matching symbol.
func (s *Store) Explore(name string) (*ExploreResult, error) {
	syms, err := s.LookupSymbol(name)
	if err != nil {
		return nil, err
	}
	if len(syms) == 0 {
		return nil, nil
	}
	sym := syms[0]
	out := &ExploreResult{Symbol: sym, Parent: sym.ParentName}

	callers, err := s.callersOf(sym)
	if err != nil {
		return nil, err
	}
	out.Callers = callers
	fanIn, err := s.FanInCount(sym)
	if err != nil {
		return nil, err
	}
	out.FanIn = fanIn

	callees, err := s.calleesOf(sym.ID)
	if err != nil {
		return nil, err
	}
	out.Callees = callees
	out.FanOut = len(callees)

	children, err := s.containsOf(sym.ID)
	if err != nil {
		return nil, err
	}
	out.Children = children

	imports, err := s.importsOfFile(sym.FileID)
	if err != nil {
		return nil, err
	}
	out.Imports = imports

	return out, nil
}

// Impact returns direct callers and file-level importers (blast radius).
func (s *Store) Impact(name string) (*ImpactResult, error) {
	syms, err := s.LookupSymbol(name)
	if err != nil {
		return nil, err
	}
	if len(syms) == 0 {
		return nil, nil
	}
	sym := syms[0]
	callers, err := s.callersOf(sym)
	if err != nil {
		return nil, err
	}
	importers, err := s.importersOfFile(sym.Path)
	if err != nil {
		return nil, err
	}
	return &ImpactResult{Symbol: sym, Callers: callers, Importers: importers}, nil
}

// Path finds a calls-path from → to (BFS, max depth 6).
func (s *Store) Path(fromName, toName string) ([]PathHop, error) {
	if fromName == "" || toName == "" {
		return nil, fmt.Errorf("from and to are required")
	}
	fromSyms, err := s.LookupSymbol(fromName)
	if err != nil {
		return nil, err
	}
	if len(fromSyms) == 0 {
		return nil, nil
	}
	start := fromSyms[0]

	type node struct {
		sym   SymbolRow
		hops  []PathHop
		depth int
	}
	queue := []node{{sym: start, depth: 0}}
	seen := map[int64]struct{}{start.ID: {}}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= 6 {
			continue
		}
		callees, err := s.calleesOf(cur.sym.ID)
		if err != nil {
			return nil, err
		}
		for _, c := range callees {
			hop := PathHop{
				From: cur.sym,
				To:   c.SymbolName,
				Line: c.Line,
				Path: c.Path,
			}
			if c.SymbolName == toName || (c.SymbolID != 0 && nameOfID(c) == toName) {
				return append(append([]PathHop{}, cur.hops...), hop), nil
			}
			nextID := c.SymbolID
			if nextID == 0 {
				// hop solo si nombre exacto único (sin prefix fallback de LookupSymbol)
				uid, ok, err := s.uniqueCallTargetID(c.SymbolName, cur.sym.FileID)
				if err != nil || !ok {
					continue
				}
				nextID = uid
			}
			if _, ok := seen[nextID]; ok {
				continue
			}
			seen[nextID] = struct{}{}
			nextSym, err := s.symbolByID(nextID)
			if err != nil || nextSym == nil {
				continue
			}
			queue = append(queue, node{
				sym:   *nextSym,
				hops:  append(append([]PathHop{}, cur.hops...), hop),
				depth: cur.depth + 1,
			})
		}
	}
	return nil, nil
}

func nameOfID(c EdgeLocus) string {
	return c.SymbolName
}

// uniqueCallTargetID returns the sole function|method|class with exact name in the project.
func (s *Store) uniqueCallTargetID(name string, fromFileID int64) (int64, bool, error) {
	if name == "" {
		return 0, false, nil
	}
	ids, err := s.queries().TargetsInProject(context.Background(), dbgen.TargetsInProjectParams{ProjectID: s.projectID, Name: name,SourceFileID:fromFileID})
	return uniqueID(ids, err)
}

func (s *Store) symbolByID(id int64) (*SymbolRow, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	r, err := s.queries().SymbolByID(context.Background(), dbgen.SymbolByIDParams{ProjectID: s.projectID, ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row := symbolRow(r.ID, r.FileID, r.Name, r.Kind, r.LineStart, r.LineEnd, r.Signature, r.Docstring, r.ParentName, r.Path, r.Language,r.CanonicalID,r.ColumnStart,r.ColumnEnd,r.ParentIdentity,r.Receiver,r.Module)
	return &row, nil
}

func (s *Store) callersOf(sym SymbolRow) ([]EdgeLocus, error) {
	return s.TopCallers(sym, maxGraphList)
}

func (s *Store) calleesOf(fromSymbolID int64) ([]EdgeLocus, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	rows, err := s.queries().Callees(context.Background(), dbgen.CalleesParams{
		Kind: EdgeCalls, SymbolID: sql.NullInt64{Int64: fromSymbolID, Valid: true}, ProjectID: s.projectID, MaxRows: maxGraphList,
	})
	if err != nil {
		return nil, err
	}
	var out []EdgeLocus
	for _, r := range rows {
		out = append(out, EdgeLocus{SymbolID: r.SymbolID.Int64, SymbolName: r.SymbolName, Path: r.Path, Line: int(r.Line), Kind: r.Kind.String})
	}
	return out, nil
}

func (s *Store) containsOf(symbolID int64) ([]string, error) {
	return s.queries().EdgeNamesBySymbol(context.Background(), dbgen.EdgeNamesBySymbolParams{
		Kind: EdgeContains, ProjectID: s.projectID, SymbolID: sql.NullInt64{Int64: symbolID, Valid: true}, MaxRows: maxGraphList,
	})
}

func (s *Store) importsOfFile(fileID int64) ([]string, error) {
	return s.queries().ImportsByFile(context.Background(), dbgen.ImportsByFileParams{Kind: EdgeImports, ProjectID: s.projectID, FileID: fileID, MaxRows: maxGraphList})
}

func (s *Store) importersOfFile(path string) ([]EdgeLocus, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	base := path
	if i := lastSlash(path); i >= 0 {
		base = path[i+1:]
	}
	rows, err := s.queries().Importers(context.Background(), dbgen.ImportersParams{
		Kind: EdgeImports, ProjectID: s.projectID, FilePath: sql.NullString{String: path, Valid: true},
		BaseName: sql.NullString{String: base, Valid: true}, MaxRows: maxGraphList,
	})
	if err != nil {
		return nil, err
	}
	var out []EdgeLocus
	for _, r := range rows {
		out = append(out, EdgeLocus{SymbolName: r.ToName, Path: r.Path, Line: int(r.Line), Kind: "import"})
	}
	return out, nil
}

func lastSlash(p string) int {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return i
		}
	}
	return -1
}

// FanInCount returns how many call sites target this symbol (uncapped).
func (s *Store) FanInCount(sym SymbolRow) (int, error) {
	if err := s.requireProject(); err != nil {
		return 0, err
	}
	n, err := s.queries().FanIn(context.Background(), dbgen.FanInParams{
		Kind: EdgeCalls, ProjectID: s.projectID, SymbolID: sql.NullInt64{Int64: sym.ID, Valid: true}, SymbolName: sym.Name,
	})
	return int(n), err
}

// CalleeNames returns distinct callee names for a symbol (for hc_symbol enrichment).
func (s *Store) CalleeNames(symbolID int64, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be > 0")
	}
	return s.queries().EdgeNamesBySymbol(context.Background(), dbgen.EdgeNamesBySymbolParams{
		Kind: EdgeCalls, ProjectID: s.projectID, SymbolID: sql.NullInt64{Int64: symbolID, Valid: true}, MaxRows: int64(limit),
	})
}

// TopCallers returns up to limit caller loci for symbol enrichment.
func (s *Store) TopCallers(sym SymbolRow, limit int) ([]EdgeLocus, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be > 0")
	}
	rows, err := s.queries().Callers(context.Background(), dbgen.CallersParams{
		Kind: EdgeCalls, ProjectID: s.projectID, SymbolID: sql.NullInt64{Int64: sym.ID, Valid: true},
		SymbolName: sym.Name, MaxRows: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	var out []EdgeLocus
	for _, r := range rows {
		out = append(out, EdgeLocus{SymbolID: r.SymbolID.Int64, SymbolName: r.SymbolName.String, Path: r.Path, Line: int(r.Line), Kind: r.Kind.String})
	}
	return out, nil
}
