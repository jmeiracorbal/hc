package migrate_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jmeiracorbal/hc/internal/migrate"
	"github.com/jmeiracorbal/hc/internal/testsql"

	_ "modernc.org/sqlite"
)

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := migrate.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// seedV4 creates a v4 shared schema without edges.to_qualifier.
func seedV4(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(testsql.SeedV4)
	if err != nil {
		t.Fatal(err)
	}
}

func hasToQualifier(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(
		testsql.HasToQualifier,
	).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func TestApplyPending_V4ToCurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	db := openRaw(t, path)
	seedV4(t, db)

	if hasToQualifier(t, db) {
		t.Fatal("v4 fixture must not have to_qualifier")
	}
	applied, err := migrate.ApplyPending(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 4 || applied[0] != 5 || applied[1] != 6 || applied[2] != 7 || applied[3] != 8 {
		t.Fatalf("applied=%v want [5 6 7 8]", applied)
	}
	if !hasToQualifier(t, db) {
		t.Fatal("expected to_qualifier after migrate")
	}
	ver, err := migrate.ReadVersion(db)
	if err != nil || ver != migrate.CurrentSchema() {
		t.Fatalf("version=%d err=%v want %d", ver, err, migrate.CurrentSchema())
	}
	var cocos int
	if err := db.QueryRow(testsql.HasCocos).Scan(&cocos); err != nil || cocos != 1 {
		t.Fatalf("cocos table missing: count=%d err=%v", cocos, err)
	}
	var root string
	if err := db.QueryRow(testsql.ProjectRoot, "p1").Scan(&root); err != nil {
		t.Fatal(err)
	}
	if root != "/tmp/p1" {
		t.Fatalf("data lost: root=%q", root)
	}
	var edgeCount int
	if err := db.QueryRow(testsql.CountEdges).Scan(&edgeCount); err != nil {
		t.Fatal(err)
	}
	if edgeCount != 0 {
		t.Fatalf("untrusted edges=%d want 0", edgeCount)
	}
}

func TestApplyPending_CurrentNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	db := openRaw(t, path)
	if _, err := migrate.ApplyPending(db); err != nil {
		t.Fatal(err)
	}
	applied, err := migrate.ApplyPending(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 0 {
		t.Fatalf("applied=%v want empty", applied)
	}
	if err := migrate.CheckReady(db); err != nil {
		t.Fatal(err)
	}
}

func TestPending_SchemaAhead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	db := openRaw(t, path)
	if _, err := migrate.ApplyPending(db); err != nil {
		t.Fatal(err)
	}
	ahead := migrate.CurrentSchema() + 1
	if _, err := db.Exec(testsql.SetSchemaVersion, strconv.Itoa(ahead)); err != nil {
		t.Fatal(err)
	}
	_, have, want, err := migrate.Pending(db)
	if !errors.Is(err, migrate.ErrSchemaAhead) {
		t.Fatalf("err=%v want ErrSchemaAhead", err)
	}
	if have != ahead || want != migrate.CurrentSchema() {
		t.Fatalf("have=%d want=%d", have, want)
	}
	if err := migrate.CheckReady(db); !errors.Is(err, migrate.ErrSchemaAhead) {
		t.Fatalf("CheckReady err=%v", err)
	}
}

func TestCheckReady_PendingV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	db := openRaw(t, path)
	seedV4(t, db)
	err := migrate.CheckReady(db)
	if !errors.Is(err, migrate.ErrMigrationsPending) {
		t.Fatalf("err=%v want ErrMigrationsPending", err)
	}
	var se *migrate.SchemaError
	if !errors.As(err, &se) || se.Have != 4 || se.Want != migrate.CurrentSchema() {
		t.Fatalf("SchemaError=%+v", err)
	}
}

func TestBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	db := openRaw(t, path)
	if _, err := migrate.ApplyPending(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	bak, err := migrate.Backup(path)
	if err != nil {
		t.Fatal(err)
	}
	if bak == "" {
		t.Fatal("empty bak path")
	}
}

func TestApplyPendingV6InvalidatesOnlyDerivedIndex(t *testing.T) {
	db := openRaw(t, filepath.Join(t.TempDir(), "hc.db"))
	// Apply the actual v5/v6 migrations, then seed data written before atomic indexing.
	for _, migration := range migrate.Migrations {
		if migration.Version > 6 {
			break
		}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := migration.Up(tx); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if _, err := tx.Exec(testsql.SetSchemaVersion, strconv.Itoa(migration.Version)); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(testsql.SeedV6); err != nil {
		t.Fatal(err)
	}
	applied, err := migrate.ApplyPending(db)
	if err != nil || len(applied) != 2 || applied[0] != 7 || applied[1] != 8 {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	for _, check := range []struct {
		name, query string
		want        int
	}{
		{"files", testsql.CountFiles, 0},
		{"symbols", testsql.CountSymbols, 0},
		{"edges", testsql.CountEdges, 0},
		{"symbols_fts", testsql.CountFTS, 0},
		{"projects", testsql.CountProjects, 2},
		{"cocos", testsql.CountCocos, 1},
	} {
		var n int
		if err := db.QueryRow(check.query).Scan(&n); err != nil || n != check.want {
			t.Fatalf("%s count=%d want=%d err=%v", check.name, n, check.want, err)
		}
	}
	var revision string
	if err := db.QueryRow(testsql.ProjectRevision, "p1").Scan(&revision); err != nil || revision != "" {
		t.Fatalf("revision=%q err=%v", revision, err)
	}
	if applied, err := migrate.ApplyPending(db); err != nil || len(applied) != 0 {
		t.Fatalf("repeated migration applied=%v err=%v", applied, err)
	}
}
