package store

import (
	"context"
	"crypto/rand"
	_ "embed"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jmeiracorbal/hc/internal/migrate"
	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

var (
	ErrIncompatibleSchema = errors.New("shared index schema incompatible; run: hc doctor --fix --yes")
	ErrMigrationsPending  = migrate.ErrMigrationsPending
	ErrNotFound           = errors.New("not found")
	ErrProjectNotEnrolled = errors.New("project not enrolled in shared index; run: hc init")
	ErrProjectRequired    = errors.New("store project id is required")
)

const (
	EdgeCalls    = "calls"
	EdgeContains = "contains"
	EdgeImports  = "imports"
)

// IndexRepository is the publishing contract used by the source indexer.
type IndexRepository interface {
	Snapshot() (IndexSnapshot, error)
	ApplyIndex(IndexSnapshot, []FileUpdate, []string) error
}

// ProjectRepository owns enrollment and removal, independently of index writes.
type ProjectRepository interface {
	EnrollProject(id, root string) error
	DeleteProject(id string) error
	Close() error
}

type projectStore struct {
	db *sql.DB
}

type projectQueries[T dbgen.DBTX] struct {
	db        T
	projectID string
}

type Store struct {
	projectQueries[*sql.DB]
}

var _ IndexRepository = (*Store)(nil)
var _ ProjectRepository = (*projectStore)(nil)

func (s *projectQueries[T]) queries() *dbgen.Queries {
	return dbgen.New(s.db)
}

// FileUpdate is a validated source snapshot to publish.
type FileUpdate struct {
	Path     string
	SHA256   string
	Language string
	Parsed   contract.ParseResult
}

type indexWriter struct {
	projectQueries[*sql.Tx]
}

// IndexSnapshot is the committed project state observed before scanning.
type IndexSnapshot struct {
	Revision string
	Files    []FileRow
}

var ErrIndexChanged = errors.New("project index changed during scan; retry the update")

type FileRow struct {
	ID        int64
	Path      string
	SHA256    string
	Language  string
	Module string
	IndexedAt int64
}

type SymbolRow struct {
	CanonicalID string
	ColumnStart, ColumnEnd int
	ParentIdentity, Receiver, Module string
	ID         int64
	FileID     int64
	Name       string
	Kind       string
	LineStart  int
	LineEnd    int
	Signature  string
	Docstring  string
	ParentName string
	Path       string
	Language   string
}

type EdgeInput struct {
	ColumnStart, LineEnd, ColumnEnd int
	Expression, TargetKind, Alias string
	Kind         string
	FromSymbolID sql.NullInt64
	ToSymbolID   sql.NullInt64
	ToName       string
	ToQualifier  string
	FromFileID   int64
	Line         int
}

type LangCallStats struct {
	Language string
	Total    int
	Resolved int
}

type EdgeLocus struct {
	SymbolID   int64
	SymbolName string
	Path       string
	Line       int
	Kind       string
}

type ExploreResult struct {
	Symbol   SymbolRow
	FanIn    int
	FanOut   int
	Callers  []EdgeLocus
	Callees  []EdgeLocus
	Parent   string
	Children []string
	Imports  []string
}

type ImpactResult struct {
	Symbol    SymbolRow
	Callers   []EdgeLocus
	Importers []EdgeLocus
}

type PathHop struct {
	From SymbolRow
	To   string
	Line int
	Path string
}

type Stats struct {
	Files           int
	Symbols         int
	Edges           int
	CallsTotal      int
	CallsResolved   int
	CallsByLanguage []LangCallStats
	ByKind          map[string]int
	LastIndexed     int64
	Hotspots        []Hotspot
}

type Hotspot struct {
	Name  string
	Path  string
	FanIn int
}

type FileContext struct {
	Path     string
	Language string
	Symbols  []SymbolRow
}

// Open opens the shared index (admin: no project scope).
// Empty DB: applies baseline migrations. Non-empty with pending: ErrMigrationsPending.
func Open(dbPath string) (ProjectRepository, error) {
	db, err := openDB(dbPath)
	if err != nil {
		return nil, err
	}
	return &projectStore{db: db}, nil
}

func openDB(dbPath string) (*sql.DB, error) {
	db, err := migrate.OpenReady(dbPath)
	if errors.Is(err, migrate.ErrSchemaTooOld) {
		return nil, fmt.Errorf("%w: %v", ErrIncompatibleSchema, err)
	}
	return db, err
}

// OpenForProject opens the shared index scoped to an enrolled project.
func OpenForProject(dbPath, projectID string) (*Store, error) {
	if projectID == "" {
		return nil, ErrProjectRequired
	}
	db, err := openDB(dbPath)
	if err != nil {
		return nil, err
	}
	s := &Store{projectQueries: projectQueries[*sql.DB]{db: db, projectID: projectID}}
	if _, err := s.indexRevision(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) ProjectID() string {
	return s.projectID
}

func (s *projectQueries[T]) requireProject() error {
	if s.projectID == "" {
		return ErrProjectRequired
	}
	return nil
}

// EnrollProject inserts or refreshes a project row (admin store).
func (s *projectStore) EnrollProject(id, root string) error {
	if id == "" || root == "" {
		return errors.New("project id and root are required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := dbgen.New(tx).EnrollProject(context.Background(), dbgen.EnrollProjectParams{
		ID: id, Root: root, EnrolledAt: time.Now().Unix(),
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteProject removes a project and all its index rows via CASCADE (admin store).
func (s *projectStore) DeleteProject(id string) error {
	if id == "" {
		return errors.New("project id is required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := dbgen.New(tx).DeleteProject(context.Background(), dbgen.DeleteProjectParams{ID: id}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *projectStore) Close() error {
	return s.db.Close()
}

func (s *Store) Close() error {
	return s.db.Close()
}

// Snapshot reads the revision and file metadata from the same SQLite snapshot.
func (s *Store) Snapshot() (IndexSnapshot, error) {
	if err := s.requireProject(); err != nil {
		return IndexSnapshot{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return IndexSnapshot{}, err
	}
	defer tx.Rollback()
	q := projectQueries[*sql.Tx]{db: tx, projectID: s.projectID}
	revision, err := q.indexRevision()
	if err != nil {
		return IndexSnapshot{}, err
	}
	files, err := q.AllFiles()
	if err != nil {
		return IndexSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return IndexSnapshot{}, err
	}
	return IndexSnapshot{Revision: revision, Files: files}, nil
}

func (s *projectQueries[T]) indexRevision() (string, error) {
	revision, err := s.queries().IndexRevision(context.Background(), dbgen.IndexRevisionParams{ID: s.projectID})
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrProjectNotEnrolled
	}
	return revision, err
}

// ApplyIndex publishes one complete scan, or leaves the previous index intact.
// The expected snapshot prevents an older concurrent scan overwriting newer data.
func (s *Store) ApplyIndex(expected IndexSnapshot, updates []FileUpdate, removed []string) error {
	if err := s.requireProject(); err != nil {
		return err
	}
	for _, update := range updates {
		if update.Path == "" || update.SHA256 == "" || update.Language == "" {
			return errors.New("file update requires path, hash and language")
		}
		if err := contract.ValidateParseResult(update.Parsed); err != nil {
			return fmt.Errorf("validate %s: %w", update.Path, err)
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w := &indexWriter{projectQueries: projectQueries[*sql.Tx]{db: tx, projectID: s.projectID}}
	actual, err := w.indexRevision()
	if err != nil {
		return err
	}
	if expected.Revision != actual {
		return ErrIndexChanged
	}

	for _, update := range updates {
		if err := w.replaceFile(update); err != nil {
			return fmt.Errorf("replace %s: %w", update.Path, err)
		}
	}
	for _, path := range removed {
		if err := w.deleteFile(path); err != nil {
			return fmt.Errorf("prune %s: %w", path, err)
		}
	}
	if len(updates) != 0 || len(removed) != 0 {
		if err := w.resolveAllEdges(); err != nil {
			return fmt.Errorf("resolve edges: %w", err)
		}
		if err := w.queries().PublishRevision(context.Background(), dbgen.PublishRevisionParams{ID: s.projectID, Revision: rand.Text()}); err != nil {
			return fmt.Errorf("publish index revision: %w", err)
		}
	}
	return tx.Commit()
}

func (s *indexWriter) buildEdges(fileID int64, refs []contract.Ref) ([]EdgeInput, error) {
	file, err := s.queries().FileByID(context.Background(), dbgen.FileByIDParams{ProjectID:s.projectID, ID:fileID})
	if err != nil {return nil,err}
	syms, err := s.SymbolsByFile(fileID)
	if err != nil {return nil,err}
	byIdentity := map[string]int64{}
	for _, sym := range syms {byIdentity[sym.CanonicalID]=sym.ID}
	resolve := func(local string) (sql.NullInt64,error) {
		if local=="" {return sql.NullInt64{},nil}
		id,ok:=byIdentity[contract.Identity(s.projectID,file.Language.String,file.Module,file.Path,local)]
		if !ok {return sql.NullInt64{},fmt.Errorf("unknown declaration %q",local)}
		return sql.NullInt64{Int64:id,Valid:true},nil
	}
	var edges []EdgeInput
	for _, ref:=range refs {
		from,err:=resolve(ref.FromID);if err!=nil{return nil,err}
		to,err:=resolve(ref.TargetID);if err!=nil{return nil,err}
		edges=append(edges,EdgeInput{Kind:ref.Kind,FromSymbolID:from,ToSymbolID:to,ToName:ref.ToName,
			ToQualifier:ref.ToQualifier,FromFileID:fileID,Line:ref.LineStart,ColumnStart:ref.ColumnStart,
			LineEnd:ref.LineEnd,ColumnEnd:ref.ColumnEnd,Expression:ref.Expression,TargetKind:ref.TargetKind,Alias:ref.Alias})
	}
	return edges,nil
}

func (s *indexWriter) replaceFile(update FileUpdate) error {
	fileID, err := s.upsertFile(update.Path, update.SHA256, update.Language, update.Parsed.Module)
	if err != nil {
		return err
	}
	if err := s.deleteFileEdges(fileID); err != nil {
		return err
	}
	if err := s.deleteFileSymbols(fileID); err != nil {
		return err
	}
	if err := s.insertSymbols(fileID, update.Parsed.Symbols); err != nil {
		return err
	}
	edges, err := s.buildEdges(fileID, update.Parsed.Refs)
	if err != nil {
		return err
	}
	return s.insertEdges(edges)
}

func (s *projectQueries[T]) GetFile(path string) (*FileRow, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	row, err := s.queries().GetFile(context.Background(), dbgen.GetFileParams{ProjectID: s.projectID, Path: path})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f := fileRow(row)
	return &f, nil
}

func fileRow(f dbgen.File) FileRow {
	return FileRow{ID: f.ID, Path: f.Path, SHA256: f.SHA256, Language: f.Language.String, Module: f.Module, IndexedAt: f.IndexedAt}
}

func (s *indexWriter) upsertFile(path, sha256, language, module string) (int64, error) {
	if err := s.requireProject(); err != nil {
		return 0, err
	}
	return s.queries().UpsertFile(context.Background(), dbgen.UpsertFileParams{
		ProjectID: s.projectID, Path: path, SHA256: sha256,
		Language: nullableText(language), IndexedAt: time.Now().Unix(), Module: module,
	})
}

func (s *indexWriter) deleteFileSymbols(fileID int64) error {
	return s.queries().DeleteFileSymbols(context.Background(), dbgen.DeleteFileSymbolsParams{FileID: fileID})
}

func (s *indexWriter) deleteFileEdges(fileID int64) error {
	return s.queries().DeleteFileEdges(context.Background(), dbgen.DeleteFileEdgesParams{FileID: fileID})
}

func (s *indexWriter) deleteFile(path string) error {
	n, err := s.queries().DeleteFile(context.Background(), dbgen.DeleteFileParams{ProjectID: s.projectID, Path: path})
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("prune %s: %w", path, ErrNotFound)
	}
	return nil
}

func (s *indexWriter) insertSymbols(fileID int64, symbols []contract.Symbol) error {
	q:=s.queries()
	ctx:=context.Background()
	file,err:=q.FileByID(ctx,dbgen.FileByIDParams{ProjectID:s.projectID,ID:fileID})
	if err!=nil{return err}
	byID:=map[string]contract.Symbol{}
	for _,sym:=range symbols{byID[sym.LocalID()]=sym}
	identity:=func(local string)string{return contract.Identity(s.projectID,file.Language.String,file.Module,file.Path,local)}
	for _,sym:=range symbols {
		parent, parentIdentity:=sym.Receiver,""
		if sym.ParentID!="" {
			p,ok:=byID[sym.ParentID];if !ok{return fmt.Errorf("unknown lexical parent %q",sym.ParentID)}
			parent=p.Name
			parentIdentity=identity(sym.ParentID)
		}
		if err:=q.InsertSymbol(ctx,dbgen.InsertSymbolParams{
			FileID:fileID,Name:sym.Name,Kind:sym.Kind,LineStart:int64(sym.LineStart),LineEnd:int64(sym.LineEnd),
			ColumnStart:int64(sym.ColumnStart),ColumnEnd:int64(sym.ColumnEnd),CanonicalID:identity(sym.LocalID()),
			Signature:nullableText(sym.Signature),Docstring:nullableText(sym.Docstring),ParentName:nullableText(parent),
			ParentIdentity:nullableText(parentIdentity),Receiver:nullableText(sym.Receiver),
		});err!=nil{return err}
	}
	return nil
}

func (s *indexWriter) insertEdges(edges []EdgeInput) error {
	q := s.queries()
	for _, e := range edges {
		if e.ToName == "" || e.Kind == "" || e.FromFileID == 0 {
			return errors.New("edge kind, target name and source file are required")
		}
		if err := q.InsertEdge(context.Background(), dbgen.InsertEdgeParams{
			Kind: e.Kind, FromSymbolID: e.FromSymbolID, ToSymbolID: e.ToSymbolID, ToName: e.ToName,
			ToQualifier: nullableText(e.ToQualifier), FromFileID: e.FromFileID, Line: int64(e.Line),
			ColumnStart:int64(e.ColumnStart),LineEnd:int64(e.LineEnd),ColumnEnd:int64(e.ColumnEnd),Expression:e.Expression,TargetKind:e.TargetKind,Alias:nullableText(e.Alias),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *projectQueries[T]) SymbolsByFile(fileID int64) ([]SymbolRow, error) {
	rows, err := s.queries().SymbolsByFile(context.Background(), dbgen.SymbolsByFileParams{ProjectID: s.projectID, FileID: fileID})
	if err != nil {
		return nil, err
	}
	var out []SymbolRow
	for _, r := range rows {
		out = append(out, symbolRow(r.ID, r.FileID, r.Name, r.Kind, r.LineStart, r.LineEnd, r.Signature, r.Docstring, r.ParentName,r.Path,r.Language,r.CanonicalID,r.ColumnStart,r.ColumnEnd,r.ParentIdentity,r.Receiver,r.Module))
	}
	return out, nil
}

func symbolRow(id, fileID int64, name, kind string, lineStart, lineEnd int64, signature, docstring, parentName sql.NullString, path string, language sql.NullString, canonicalID string, columnStart,columnEnd int64,parentIdentity,receiver sql.NullString,module string) SymbolRow {
	return SymbolRow{CanonicalID:canonicalID,ColumnStart:int(columnStart),ColumnEnd:int(columnEnd),ParentIdentity:parentIdentity.String,Receiver:receiver.String,Module:module,ID: id, FileID: fileID, Name: name, Kind: kind, LineStart: int(lineStart), LineEnd: int(lineEnd),
		Signature: signature.String, Docstring: docstring.String, ParentName: parentName.String, Path: path, Language: language.String}
}

// resolveAllEdges links call edges to symbols. Precision over recall:
// qualifier+name unique, else same-file unique name, else project-wide unique name.
// Only kind=calls; contains/imports keep to_symbol_id from buildEdges.
func (s *indexWriter) resolveAllEdges() error {
	if err := s.requireProject(); err != nil {
		return err
	}
	q := s.queries()
	ctx := context.Background()
	if err := q.ResetCallTargets(ctx, dbgen.ResetCallTargetsParams{Kind: EdgeCalls, ProjectID: s.projectID}); err != nil {
		return err
	}
	pending, err := q.ListCallEdges(ctx, dbgen.ListCallEdgesParams{ProjectID: s.projectID, Kind: EdgeCalls})
	if err != nil {
		return err
	}
	for _, p := range pending {
		sid, ok, err := s.resolveCallTarget(p.ToName, p.ToQualifier.String, p.FromFileID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := q.SetCallTarget(ctx, dbgen.SetCallTargetParams{ID: p.ID, ToSymbolID: sql.NullInt64{Int64: sid, Valid: true}}); err != nil {
			return err
		}
	}
	return nil
}

func (s *indexWriter) resolveCallTarget(name, qualifier string, fromFileID int64) (int64, bool, error) {
	q := s.queries()
	ctx := context.Background()
	var ids []int64
	var err error
	if qualifier != "" {
		ids, err = q.QualifiedTargetsInFile(ctx, dbgen.QualifiedTargetsInFileParams{
			FileID: fromFileID, Name: name, Qualifier: nullableText(qualifier),
		})
		if err != nil || len(ids) == 1 {
			return uniqueID(ids, err)
		}
		ids, err = q.QualifiedTargetsInProject(ctx, dbgen.QualifiedTargetsInProjectParams{
			ProjectID: s.projectID, Name: name, Qualifier: nullableText(qualifier),SourceFileID:fromFileID,
		})
		return uniqueID(ids, err)
	}
	ids, err = q.TargetsInFile(ctx, dbgen.TargetsInFileParams{FileID: fromFileID, Name: name})
	if err != nil || len(ids) == 1 {
		return uniqueID(ids, err)
	}
	ids, err = q.TargetsInProject(ctx, dbgen.TargetsInProjectParams{ProjectID: s.projectID, Name: name,SourceFileID:fromFileID})
	return uniqueID(ids, err)
}

func uniqueID(ids []int64, err error) (int64, bool, error) {
	if err != nil || len(ids) != 1 {
		return 0, false, err
	}
	return ids[0], true, nil
}

func (s *projectQueries[T]) Stats() (Stats, error) {
	if err := s.requireProject(); err != nil {
		return Stats{}, err
	}
	ctx := context.Background()
	q := s.queries()
	st := Stats{ByKind: map[string]int{}}
	files, err := q.CountFiles(ctx, dbgen.CountFilesParams{ProjectID: s.projectID})
	if err != nil {
		return st, err
	}
	st.Files = int(files)
	symbols, err := q.CountSymbols(ctx, dbgen.CountSymbolsParams{ProjectID: s.projectID})
	if err != nil {
		return st, err
	}
	st.Symbols = int(symbols)
	edges, err := q.CountEdges(ctx, dbgen.CountEdgesParams{ProjectID: s.projectID})
	if err != nil {
		return st, err
	}
	st.Edges = int(edges)
	counts, err := q.CountCalls(ctx, dbgen.CountCallsParams{ProjectID: s.projectID, Kind: EdgeCalls})
	if err != nil {
		return st, err
	}
	st.CallsTotal, st.CallsResolved = int(counts.Total), int(counts.Resolved)
	langs, err := q.CallsByLanguage(ctx, dbgen.CallsByLanguageParams{ProjectID: s.projectID, Kind: EdgeCalls})
	if err != nil {
		return st, err
	}
	for _, lc := range langs {
		st.CallsByLanguage = append(st.CallsByLanguage, LangCallStats{Language: lc.Language.String, Total: int(lc.Total), Resolved: int(lc.Resolved)})
	}
	sort.Slice(st.CallsByLanguage, func(i, j int) bool {
		ui := st.CallsByLanguage[i].Total - st.CallsByLanguage[i].Resolved
		uj := st.CallsByLanguage[j].Total - st.CallsByLanguage[j].Resolved
		if ui != uj {
			return ui > uj
		}
		return st.CallsByLanguage[i].Language < st.CallsByLanguage[j].Language
	})
	byKind, err := q.SymbolsByKind(ctx, dbgen.SymbolsByKindParams{ProjectID: s.projectID})
	if err != nil {
		return st, err
	}
	for _, row := range byKind {
		st.ByKind[row.Kind] = int(row.Total)
	}
	last, err := q.LastIndexed(ctx, dbgen.LastIndexedParams{ProjectID: s.projectID})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	st.LastIndexed = last
	st.Hotspots, err = s.Hotspots(5)
	return st, err
}

func (s *projectQueries[T]) Hotspots(limit int) ([]Hotspot, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be > 0")
	}
	rows, err := s.queries().Hotspots(context.Background(), dbgen.HotspotsParams{Kind: EdgeCalls, ProjectID: s.projectID, MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	var out []Hotspot
	for _, r := range rows {
		out = append(out, Hotspot{Name: r.ToName, Path: r.Path.String, FanIn: int(r.FanIn)})
	}
	return out, nil
}

func (s *Store) LookupSymbol(name string) ([]SymbolRow, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	q := s.queries()
	ctx := context.Background()
	exact, err := q.LookupExact(ctx, dbgen.LookupExactParams{ProjectID: s.projectID, Name: name})
	if err != nil {
		return nil, err
	}
	var out []SymbolRow
	for _, r := range exact {
		out = append(out, symbolRow(r.ID, r.FileID, r.Name, r.Kind, r.LineStart, r.LineEnd, r.Signature, r.Docstring, r.ParentName, r.Path, r.Language,r.CanonicalID,r.ColumnStart,r.ColumnEnd,r.ParentIdentity,r.Receiver,r.Module))
	}
	if len(out) > 0 {
		return out, nil
	}
	prefix, err := q.LookupPrefix(ctx, dbgen.LookupPrefixParams{ProjectID: s.projectID, Name: name})
	if err != nil {
		return nil, err
	}
	for _, r := range prefix {
		out = append(out, symbolRow(r.ID, r.FileID, r.Name, r.Kind, r.LineStart, r.LineEnd, r.Signature, r.Docstring, r.ParentName, r.Path, r.Language,r.CanonicalID,r.ColumnStart,r.ColumnEnd,r.ParentIdentity,r.Receiver,r.Module))
	}
	return out, nil
}

//go:embed sql/fts_search.sql
var ftsSearchSQL string

// FTSSearch uses SQLite's native FTS5 MATCH and rowid syntax.
func (s *Store) FTSSearch(query string, limit int) ([]SymbolRow, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be > 0")
	}
	rows, err := s.db.QueryContext(context.Background(), ftsSearchSQL, s.projectID, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SymbolRow
	for rows.Next() {
		var r SymbolRow
		if err := rows.Scan(&r.ID, &r.FileID, &r.Name, &r.Kind, &r.LineStart, &r.LineEnd,
			&r.Signature, &r.Docstring, &r.ParentName, &r.Path, &r.Language,&r.CanonicalID,&r.ColumnStart,&r.ColumnEnd,&r.ParentIdentity,&r.Receiver,&r.Module); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) FileContext(path string) (*FileContext, error) {
	f, err := s.GetFile(path)
	if err != nil || f == nil {
		return nil, err
	}
	symbols, err := s.SymbolsByFile(f.ID)
	if err != nil {
		return nil, err
	}
	return &FileContext{Path: path, Language: f.Language, Symbols: symbols}, nil
}

func (s *projectQueries[T]) AllFiles() ([]FileRow, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	rows, err := s.queries().ListFiles(context.Background(), dbgen.ListFilesParams{ProjectID: s.projectID})
	if err != nil {
		return nil, err
	}
	var out []FileRow
	for _, f := range rows {
		out = append(out, fileRow(f))
	}
	return out, nil
}

func nullableText(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}
