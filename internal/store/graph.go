package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

const maxGraphList = 20

// Explore returns the structural neighborhood of one exact, unambiguous declaration.
func (s *Store) Explore(name string) (*ExploreResult, error) {
	sym, err := s.graphSymbol(name)
	if err != nil || sym == nil {
		return nil, err
	}
	out := &ExploreResult{Symbol: *sym}
	if sym.ParentIdentity!=""||sym.ReceiverIdentity!=""{out.Parent=sym.ParentName}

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

	callees, err := s.CallOccurrences(sym.ID, maxGraphList)
	if err != nil {
		return nil, err
	}
	out.Callees = callees
	out.FanOut, err = s.resolvedFanOut(sym.ID)
	if err != nil { return nil,err }

	children, err := s.queries().Children(context.Background(),dbgen.ChildrenParams{ProjectID:s.projectID,Identity:nullableText(sym.CanonicalID),MaxRows:maxGraphList})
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
	importers, err := s.importersOfModule(*sym)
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
		callees,err:=s.CallOccurrences(cur.sym.ID, maxGraphList)
		if err!=nil {return nil,err}
		for _,c:=range callees {
			if c.SymbolID==0 {continue}
			hop:=PathHop{From:cur.sym,To:c.SymbolName,ToIdentity:c.CanonicalID,Line:c.Line,Column:c.Column,Path:c.Path}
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
	rows,err:=s.queries().GraphSymbol(context.Background(),dbgen.GraphSymbolParams{ProjectID:s.projectID,Selector:name})
	if err!=nil{return nil,err}
	if len(rows)==0{return nil,nil}
	if len(rows)>1{return nil,fmt.Errorf("ambiguous declaration %q; use a canonical identity from hc symbol",name)}
	r:=rows[0]
	row:=symbolRow(dbgen.SymbolsByFileRow(r))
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
	row := symbolRow(dbgen.SymbolsByFileRow(r))
	return &row, nil
}

// CallOccurrences returns call sites, including explicitly unverified references.
func (s *Store) CallOccurrences(fromSymbolID int64, limit int) ([]EdgeLocus, error) {
	if limit <= 0 {return nil,fmt.Errorf("limit must be > 0")}
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	rows, err := s.queries().Callees(context.Background(), dbgen.CalleesParams{
		Kind: EdgeCalls, SymbolID: sql.NullInt64{Int64: fromSymbolID, Valid: true}, ProjectID: s.projectID, MaxRows: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	var out []EdgeLocus
	for _, r := range rows {
		name:=r.Expression
		if r.Resolution==contract.Resolved {
			if !r.SymbolID.Valid||!r.ResolvedName.Valid||!r.CanonicalID.Valid{return nil,fmt.Errorf("resolved call at %s:%d has no declaration",r.Path,r.Line)}
			name=r.ResolvedName.String
		}
		out=append(out,EdgeLocus{SymbolID:r.SymbolID.Int64,SymbolName:name,CanonicalID:r.CanonicalID.String,
			DeclarationPath:r.DeclarationPath.String,Path:r.Path,Line:int(r.Line),Column:int(r.ColumnStart),Kind:r.Kind.String,Resolution:r.Resolution})
	}
	return out, nil
}

func (s *Store) importsOfFile(fileID int64) ([]EdgeLocus, error) {
	rows,err:=s.queries().ImportsByFile(context.Background(),dbgen.ImportsByFileParams{Kind:EdgeImports,ProjectID:s.projectID,FileID:fileID,MaxRows:maxGraphList})
	if err!=nil{return nil,err}
	var out []EdgeLocus
	for _,r:=range rows {
		out=append(out,EdgeLocus{SymbolName:r.ToName,CanonicalID:r.TargetModule.String,Path:r.Path,Line:int(r.Line),Column:int(r.ColumnStart),Kind:"import",Resolution:r.Resolution})
	}
	return out,nil
}

func (s *Store) importersOfModule(sym SymbolRow) ([]EdgeLocus, error) {
	if err := s.requireProject(); err != nil {return nil,err}
	module := contract.ModuleIdentity(s.projectID,sym.Language,sym.Module)
	rows,err:=s.queries().Importers(context.Background(),dbgen.ImportersParams{
		Kind:EdgeImports,ProjectID:s.projectID,TargetModule:nullableText(module),MaxRows:maxGraphList,
	})
	if err!=nil{return nil,err}
	var out []EdgeLocus
	for _,r:=range rows {
		out=append(out,EdgeLocus{SymbolName:r.ToName,CanonicalID:module,Path:r.Path,Line:int(r.Line),Column:int(r.ColumnStart),Kind:"import",Resolution:contract.Resolved})
	}
	return out,nil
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
		out = append(out, EdgeLocus{SymbolID: r.SymbolID.Int64, SymbolName: r.SymbolName.String, CanonicalID:r.CanonicalID.String, Path: r.Path, Line: int(r.Line),Column:int(r.ColumnStart), Kind: r.Kind.String,Resolution:contract.Resolved})
	}
	return out, nil
}

func (s *Store) resolvedFanOut(id int64) (int,error) {
	n,err:=s.queries().ResolvedFanOut(context.Background(),dbgen.ResolvedFanOutParams{ProjectID:s.projectID,SymbolID:sql.NullInt64{Int64:id,Valid:true}})
	return int(n),err
}
