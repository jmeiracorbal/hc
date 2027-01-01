package registry

import (
	"errors"
	"testing"
	"time"

	"github.com/jmeiracorbal/hc/internal/config"
)

func TestCocoRepository(t *testing.T) {
	config.SetDataRootForTest(t.TempDir())
	t.Cleanup(func() { config.SetDataRootForTest("") })
	r, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	rec := Record{ID: "test/lang", Language: "lang", Version: "1", Priority: 10, Contract: "wasm/v1",
		WasmPath: "/test.wasm", ManifestPath: "/test.toml", InstalledAt: time.Now().UTC()}
	if err := r.Upsert(rec); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(rec.ID)
	if err != nil || got != rec {
		t.Fatalf("record=%+v err=%v want %+v", got, err, rec)
	}
	rec.Version = "2"
	if err := r.Upsert(rec); err != nil {
		t.Fatal(err)
	}
	list, err := r.ByLanguage(rec.Language)
	if err != nil || len(list) != 1 || list[0].Version != rec.Version {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if err := r.Delete(rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(rec.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing get: %v", err)
	}
	if err := r.Delete(rec.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing delete: %v", err)
	}
	list, err = r.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
}
