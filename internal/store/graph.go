package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

const maxGraphList = 20

// Explore returns the structural neighborhood of one exact, unambiguous declaration.
func (s *Store) Explore(name string) (*ExploreResult, error) {
	sym, err := s.graphSymbol(name)
	if err != nil || sym == nil {
		return nil, err
	}
	out := &ExploreResult{Symbol: *sym, Parent: sym.ParentName}

	callers, err := s.TopCallers(*sym, maxGraphList)
	if err != nil {
		return nil, err
	}
	out.Callers = callers
	fanIn, err := s.FanInCount(*sym)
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
	sym, err := s.graphSymbol(name)
	if err != nil || sym == nil {
		return nil, err
	}
	callers, err := s.TopCallers(*sym, maxGraphList)
	if err != nil {
		return nil, err
	}
	importers, err := s.importersOfFile(sym.Path)
	if err != nil {
		return nil, err
	}
	return &ImpactResult{Symbol: *sym, Callers: callers, Importers: importers}, nil
}

// Path finds a calls-path from → to (BFS, max depth 6).
func (s *Store) Path(fromName, toName string) ([]PathHop, error) {
	if fromName == "" || toName == "" {
		return nil, fmt.Errorf("from and to are required")
	}
	start, err := s.graphSymbol(fromName)
	if err != nil || start == nil { return nil, err }
	target, err := s.graphSymbol(toName)
	if err != nil || target == nil { return nil, err }
	type node struct {
		sym SymbolRow
		hops []PathHop
		depth int
	}
	queue := []node{{sym:*start}}
	seen := map[int64]struct{}{start.ID:{}}
	for len(queue)>0 {
		cur:=queue[0]
		queue=queue[1:]
		if cur.depth>=6 { continue }
		callees,err:=s.calleesOf(cur.sym.ID)
		if err!=nil {return nil,err}
		for _,c:=range callees {
			if c.SymbolID==0 {continue}
			hop:=PathHop{From:cur.sym,To:c.SymbolName,Line:c.Line,Path:c.Path}
			hops:=append(append([]PathHop{},cur.hops...),hop)
			if c.SymbolID==target.ID {return hops,nil}
			if _,ok:=seen[c.SymbolID];ok {continue}
			next,err:=s.symbolByID(c.SymbolID)
			if err!=nil {return nil,err}
			if next==nil {return nil,fmt.Errorf("resolved declaration %d is missing",c.SymbolID)}
			seen[c.SymbolID]=struct{}{}
			queue=append(queue,node{sym:*next,hops:hops,depth:cur.depth+1})
		}
	}
	return nil,nil
}

// graphSymbol uses exact declaration discovery only; a prefix or homonym
// must never select a graph endpoint implicitly.
func (s *Store) graphSymbol(name string) (*SymbolRow,error) {
	if err:=s.requireProject();err!=nil{return nil,err}
	rows,err:=s.queries().GraphSymbol(context.Background(),dbgen.GraphSymbolParams{ProjectID:s.projectID,Name:name})
	if err!=nil{return nil,err}
	if len(rows)==0{return nil,nil}
	if len(rows)>1{return nil,fmt.Errorf("ambiguous declaration %q; inspect matching symbols with hc symbol",name)}
	r:=rows[0]
	row:=symbolRow(r.ID,r.FileID,r.Name,r.Kind,r.LineStart,r.LineEnd,r.Signature,r.Docstring,r.ParentName,r.Path,r.Language,r.CanonicalID,r.ColumnStart,r.ColumnEnd,r.ParentIdentity,r.Receiver,r.Module)
	return &row,nil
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
		Kind: EdgeCalls, ProjectID: s.projectID, SymbolID: sql.NullInt64{Int64: sym.ID, Valid: true},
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
		MaxRows: int64(limit),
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
