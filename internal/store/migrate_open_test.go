package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/hc/internal/migrate"
	"github.com/jmeiracorbal/hc/internal/testsql"
)

func TestOpen_PendingMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	db, err := migrate.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(testsql.SeedV4)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = Open(path)
	if !errors.Is(err, ErrMigrationsPending) {
		t.Fatalf("err=%v want ErrMigrationsPending", err)
	}
}

func TestOpen_EmptyBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := migrate.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ver, err := migrate.ReadVersion(db)
	if err != nil || ver != migrate.CurrentSchema() {
		t.Fatalf("ver=%d err=%v", ver, err)
	}
}
