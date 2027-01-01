package migrate

import (
	"context"
	_ "embed"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jmeiracorbal/hc/internal/config"
	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"

	_ "modernc.org/sqlite"
)

var (
	ErrSchemaAhead       = errors.New("schema ahead of binary; upgrade hc")
	ErrSchemaTooOld      = errors.New("schema too old; recreate with: hc doctor --fix --yes")
	ErrMigrationsPending = errors.New("migrations pending; run: hc migrate")
)

// Migration is one forward schema step.
type Migration struct {
	Version int
	Name    string
	Up      func(*sql.Tx) error
}

// SchemaError carries have/want for schema readiness failures.
type SchemaError struct {
	Have int
	Want int
	Err  error
}

func (e *SchemaError) Error() string {
	return fmt.Sprintf("%v: have %d want %d", e.Err, e.Have, e.Want)
}

func (e *SchemaError) Unwrap() error { return e.Err }

// Migrations is the ordered forward-only registry.
var Migrations = []Migration{
	{
		Version: 5,
		Name:    "baseline_v5",
		Up:      upEnsureV5,
	},
	{
		Version: 6,
		Name:    "cocos_registry",
		Up:      upEnsureV6Cocos,
	},
	{
		Version: 7,
		Name:    "atomic_index_publication",
		Up:      upAtomicIndexPublication,
	},
	{Version: 8, Name: "canonical_parser_contract", Up: upCanonicalContract},
}

//go:embed sql/005_meta.sql
var metaDDL string

//go:embed sql/005_base.sql
var baselineDDL string

//go:embed sql/006_cocos.sql
var cocosDDL string

//go:embed sql/fts_schema.sql
var ftsDDL string

//go:embed sql/007_revision.sql
var revisionDDL string

//go:embed sql/007_invalidate.sql
var invalidateDDL string

//go:embed sql/008_contract.sql
var canonicalContractDDL string

//go:embed sql/007_fts_insert.sql
var ftsInsertDDL string

//go:embed sql/005_qualifier.sql
var qualifierDDL string

//go:embed sql/table_exists.sql
var tableExistsSQL string

//go:embed sql/column_exists.sql
var columnExistsSQL string

//go:embed sql/foreign_keys.sql
var foreignKeysSQL string

//go:embed sql/journal_mode.sql
var journalModeSQL string

//go:embed sql/checkpoint.sql
var checkpointSQL string


func CurrentSchema() int {
	return config.SchemaVersion
}

func OpenDB(dbPath string) (*sql.DB, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("db path is required")
	}
	db, err := sql.Open("sqlite", openDSN(dbPath))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func openDSN(dbPath string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath)}
	q := u.Query()
	q.Set("_foreign_keys", "on")
	q.Set("_journal_mode", "WAL")
	u.RawQuery = q.Encode()
	return u.String()
}

// ReadVersion returns meta.schema_version as int. 0 if missing or no meta table.
func ReadVersion(db *sql.DB) (int, error) {
	exists, err := tableExists(db, "meta")
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}
	value, err := dbgen.New(db).ReadSchemaVersion(context.Background(), dbgen.ReadSchemaVersionParams{Key: config.SchemaVersionKey})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid schema_version %q: %w", value, err)
	}
	return n, nil
}

// IsEmpty reports a brand-new DB: no schema_version and no projects table/rows.
func IsEmpty(db *sql.DB) (bool, error) {
	have, err := ReadVersion(db)
	if err != nil {
		return false, err
	}
	if have != 0 {
		return false, nil
	}
	exists, err := tableExists(db, "projects")
	if err != nil {
		return false, err
	}
	if !exists {
		return true, nil
	}
	n, err := ProjectCount(db)
	return n == 0, err
}

// Pending returns migrations with Version in (have, want].
func Pending(db *sql.DB) (pending []Migration, have, want int, err error) {
	have, err = ReadVersion(db)
	if err != nil {
		return nil, 0, 0, err
	}
	want = CurrentSchema()
	if have > want {
		return nil, have, want, &SchemaError{Have: have, Want: want, Err: ErrSchemaAhead}
	}
	for _, m := range Migrations {
		if m.Version > have && m.Version <= want {
			pending = append(pending, m)
		}
	}
	return pending, have, want, nil
}

// CheckReady returns nil when schema matches current binary.
// Empty DBs are ready for Open to ApplyPending baseline.
func CheckReady(db *sql.DB) error {
	empty, err := IsEmpty(db)
	if err != nil {
		return err
	}
	if empty {
		return nil
	}
	have, err := ReadVersion(db)
	if err != nil {
		return err
	}
	want := CurrentSchema()
	if have == want {
		return nil
	}
	if have > want {
		return &SchemaError{Have: have, Want: want, Err: ErrSchemaAhead}
	}
	if have > 0 && have < 4 {
		return &SchemaError{Have: have, Want: want, Err: ErrSchemaTooOld}
	}
	// have==0 con datos, o have in [4, want)
	return &SchemaError{Have: have, Want: want, Err: ErrMigrationsPending}
}

// ApplyPending runs each pending migration in its own transaction.
func ApplyPending(db *sql.DB) (applied []int, err error) {
	pending, have, want, err := Pending(db)
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, nil
	}
	empty, err := IsEmpty(db)
	if err != nil {
		return nil, err
	}
	if !empty && have > 0 && have < 4 {
		return nil, &SchemaError{Have: have, Want: want, Err: ErrSchemaTooOld}
	}
	for _, m := range pending {
		if m.Up == nil {
			return applied, fmt.Errorf("migration %d (%s): Up is required", m.Version, m.Name)
		}
		tx, err := db.Begin()
		if err != nil {
			return applied, err
		}
		if err := m.Up(tx); err != nil {
			_ = tx.Rollback()
			return applied, fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		if err := setVersion(tx, m.Version); err != nil {
			_ = tx.Rollback()
			return applied, fmt.Errorf("migration %d (%s) set version: %w", m.Version, m.Name, err)
		}
		if err := tx.Commit(); err != nil {
			return applied, err
		}
		applied = append(applied, m.Version)
	}
	return applied, nil
}

func setVersion(tx *sql.Tx, version int) error {
	return dbgen.New(tx).SetSchemaVersion(context.Background(), dbgen.SetSchemaVersionParams{
		Key: config.SchemaVersionKey, Value: strconv.Itoa(version),
	})
}

func upEnsureV5(tx *sql.Tx) error {
	if _, err := tx.Exec(metaDDL); err != nil {
		return err
	}
	exists, err := tableExists(tx, "projects")
	if err != nil {
		return err
	}
	if !exists {
		for _, ddl := range []string{baselineDDL, ftsDDL, cocosDDL} {
			if _, err := tx.Exec(ddl); err != nil {
				return err
			}
		}
		return nil
	}
	edgesExist, err := tableExists(tx, "edges")
	if err != nil {
		return err
	}
	if edgesExist {
		hasCol, err := columnExists(tx, "edges", "to_qualifier")
		if err != nil {
			return err
		}
		if !hasCol {
			if _, err := tx.Exec(qualifierDDL); err != nil {
				return err
			}
		}
	}
	return nil
}

func upEnsureV6Cocos(tx *sql.Tx) error {
	_, err := tx.Exec(cocosDDL)
	return err
}

// upAtomicIndexPublication discards derived data written without atomic guarantees.
// Project enrollment and the extension registry remain intact.
func upAtomicIndexPublication(tx *sql.Tx) error {
	for _, ddl := range []string{revisionDDL, ftsDDL, invalidateDDL, ftsInsertDDL} {
		if _, err := tx.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

func upCanonicalContract(tx *sql.Tx) error {
	if _, err := tx.Exec(invalidateDDL); err != nil {
		return err
	}
	_, err := tx.Exec(canonicalContractDDL)
	return err
}

type schemaReader interface {
	QueryRow(query string, args ...any) *sql.Row
}

func tableExists(db schemaReader, table string) (bool, error) {
	var n int
	err := db.QueryRow(tableExistsSQL, table).Scan(&n)
	return n != 0, err
}

func columnExists(tx *sql.Tx, table, column string) (bool, error) {
	var n int
	err := tx.QueryRow(columnExistsSQL, table, column).Scan(&n)
	return n != 0, err
}

// OpenReady opens the shared database, applying migrations only to a new database.
func OpenReady(path string) (*sql.DB, error) {
	db, err := OpenDB(path)
	if err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			_ = db.Close()
		}
	}()
	on, err := ForeignKeys(db)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, errors.New("sqlite foreign_keys pragma is off")
	}
	empty, err := IsEmpty(db)
	if err != nil {
		return nil, err
	}
	if empty {
		if _, err := ApplyPending(db); err != nil {
			return nil, err
		}
	} else if err := CheckReady(db); err != nil {
		return nil, err
	}
	ready = true
	return db, nil
}

func ForeignKeys(db *sql.DB) (bool, error) {
	var on int
	err := db.QueryRow(foreignKeysSQL).Scan(&on)
	return on == 1, err
}

func JournalMode(db *sql.DB) (string, error) {
	var mode string
	err := db.QueryRow(journalModeSQL).Scan(&mode)
	return mode, err
}

func ProjectCount(db *sql.DB) (int, error) {
	n, err := dbgen.New(db).CountProjects(context.Background())
	return int(n), err
}

func GlobalCallCounts(db *sql.DB, kind string) (total, resolved int, err error) {
	counts, err := dbgen.New(db).GlobalCallCounts(context.Background(), dbgen.GlobalCallCountsParams{Kind: kind})
	return int(counts.Total), int(counts.Resolved), err
}

// Backup checkpoints WAL then copies dbPath to <db>.bak.<utc>.
func Backup(dbPath string) (bakPath string, err error) {
	if dbPath == "" {
		return "", fmt.Errorf("db path is required")
	}
	if _, err := os.Stat(dbPath); err != nil {
		return "", err
	}
	db, err := OpenDB(dbPath)
	if err != nil {
		return "", err
	}
	if _, err := db.Exec(checkpointSQL); err != nil {
		_ = db.Close()
		return "", fmt.Errorf("wal_checkpoint: %w", err)
	}
	if err := db.Close(); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	bakPath = dbPath + ".bak." + stamp
	if err := copyFile(dbPath, bakPath); err != nil {
		return "", err
	}
	return bakPath, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	if _, err := io.Copy(out, in); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}
