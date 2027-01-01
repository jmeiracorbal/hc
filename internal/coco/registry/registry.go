package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/jmeiracorbal/hc/internal/config"
	"github.com/jmeiracorbal/hc/internal/migrate"

	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

// Record is an installed coco row.
type Record struct {
	ID           string
	Language     string
	Version      string
	Priority     int
	Contract     string
	WasmPath     string
	ManifestPath string
	InstalledAt  time.Time
}

// Open opens the shared hc.db (ensuring schema) for coco registry access.
func Open() (CocoRepository, error) {
	path, err := config.EnsureSharedIndex()
	if err != nil {
		return nil, err
	}
	db, err := migrate.OpenReady(path)
	if err != nil {
		return nil, err
	}
	return &repository{db: db}, nil
}

// CocoRepository is the language extension persistence contract.
type CocoRepository interface {
	Upsert(Record) error
	Get(id string) (Record, error)
	List() ([]Record, error)
	ByLanguage(language string) ([]Record, error)
	Delete(id string) error
	Close() error
}

var ErrNotFound = errors.New("coco not found")

type repository struct {
	db *sql.DB
}

var _ CocoRepository = (*repository)(nil)

func (r *repository) Close() error {
	return r.db.Close()
}

// DirForID returns the install directory for a coco id (author/name).
func DirForID(id string) (string, error) {
	root, err := config.DataRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "cocos", id), nil
}

// Upsert inserts or replaces a coco record.
func (r *repository) Upsert(rec Record) error {
	if rec.ID == "" || rec.Language == "" || rec.Version == "" || rec.WasmPath == "" || rec.ManifestPath == "" || rec.Contract == "" {
		return errors.New("id, language, version, contract, wasm_path, manifest_path are required")
	}
	if rec.InstalledAt.IsZero() {
		rec.InstalledAt = time.Now().UTC()
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := dbgen.New(tx).UpsertCoco(context.Background(), dbgen.UpsertCocoParams{
		ID: rec.ID, Language: rec.Language, Version: rec.Version, Priority: int64(rec.Priority), Contract: rec.Contract,
		WasmPath: rec.WasmPath, ManifestPath: rec.ManifestPath, InstalledAt: rec.InstalledAt.UTC().Format(time.RFC3339Nano),
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// List returns all installed coco records.
func (r *repository) List() ([]Record, error) {
	rows, err := dbgen.New(r.db).ListCocos(context.Background())
	if err != nil {
		return nil, err
	}
	return records(rows)
}

// Get returns one record by id.
func (r *repository) Get(id string) (Record, error) {
	row, err := dbgen.New(r.db).GetCoco(context.Background(), dbgen.GetCocoParams{ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err != nil {
		return Record{}, err
	}
	return record(row)
}

// Delete removes a coco record by id.
func (r *repository) Delete(id string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	n, err := dbgen.New(tx).DeleteCoco(context.Background(), dbgen.DeleteCocoParams{ID: id})
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return tx.Commit()
}

// ByLanguage returns installed records with the given language key.
func (r *repository) ByLanguage(language string) ([]Record, error) {
	rows, err := dbgen.New(r.db).CocosByLanguage(context.Background(), dbgen.CocosByLanguageParams{Language: language})
	if err != nil {
		return nil, err
	}
	return records(rows)
}

func records(rows []dbgen.Coco) ([]Record, error) {
	var out []Record
	for _, row := range rows {
		rec, err := record(row)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

func record(row dbgen.Coco) (Record, error) {
	at, err := time.Parse(time.RFC3339Nano, row.InstalledAt)
	if err != nil {
		return Record{}, fmt.Errorf("coco %s installed_at: %w", row.ID, err)
	}
	return Record{ID: row.ID, Language: row.Language, Version: row.Version, Priority: int(row.Priority),
		Contract: row.Contract, WasmPath: row.WasmPath, ManifestPath: row.ManifestPath, InstalledAt: at}, nil
}
