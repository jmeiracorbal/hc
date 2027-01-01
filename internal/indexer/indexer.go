package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	ignore "github.com/sabhiram/go-gitignore"

	"github.com/jmeiracorbal/hc/internal/coco"
	"github.com/jmeiracorbal/hc/internal/config"
	"github.com/jmeiracorbal/hc/internal/store"
)

const binaryCheckBytes = 512

type Result struct {
	Indexed int
	Skipped int
	Pruned  int
}

func IndexPath(start string, force bool) (Result, error) {
	root, id, dbPath, err := config.ResolveProject(start)
	if err != nil {
		return Result{}, err
	}

	st, err := openStore(id, dbPath)
	if err != nil {
		return Result{}, err
	}
	defer st.Close()
	return scanProject(st, root, force)
}

func scanProject(st store.IndexRepository, root string, force bool) (Result, error) {
	pins, err := coco.LoadPins(root)
	if err != nil {
		return Result{}, err
	}
	cache := coco.NewCache(context.Background())
	defer cache.Close()
	resolver, err := coco.LoadResolver(cache)
	if err != nil {
		return Result{}, err
	}

	gi, err := loadGitignore(root)
	if err != nil {
		return Result{}, err
	}
	expected, err := st.Snapshot()
	if err != nil {
		return Result{}, err
	}
	previous := make(map[string]store.FileRow, len(expected.Files))
	for _, f := range expected.Files {
		previous[f.Path] = f
	}

	var result Result
	seen := map[string]struct{}{}
	var updates []store.FileUpdate
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk %s: %w", path, walkErr)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if rel != "." {
				if _, skip := config.AlwaysIgnore[d.Name()]; skip || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() || shouldSkipFile(rel, gi) {
			return nil
		}

		c, err := resolver.Resolve(path, pins)
		if err != nil {
			return fmt.Errorf("resolve coco %s: %w", rel, err)
		}
		if c == nil {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		if isBinary(data) {
			return nil
		}

		seen[rel] = struct{}{}
		sha := sha256Hex(data)
		if old, ok := previous[rel]; !force && ok && old.SHA256 == sha && old.Language == c.Language() {
			result.Skipped++
			return nil
		}

		parsed, err := coco.ParseAndValidate(c, data, path)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		updates = append(updates, store.FileUpdate{
			Path: rel, SHA256: sha, Language: c.Language(), Parsed: parsed,
		})
		return nil
	})
	if err != nil {
		return Result{}, err
	}

	var removed []string
	for _, f := range expected.Files {
		if _, ok := seen[f.Path]; !ok {
			removed = append(removed, f.Path)
		}
	}

	if err := st.ApplyIndex(expected, updates, removed); err != nil {
		return Result{}, err
	}
	result.Indexed = len(updates)
	result.Pruned = len(removed)
	return result, nil
}

func openStore(id, dbPath string) (*store.Store, error) {
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("shared index not found at %s. Run: hc setup", dbPath)
		}
		return nil, err
	}
	return store.OpenForProject(dbPath, id)
}

func RequireStore(start string) (*store.Store, error) {
	_, id, dbPath, err := config.ResolveProject(start)
	if err != nil {
		return nil, err
	}
	return openStore(id, dbPath)
}

func loadGitignore(root string) (*ignore.GitIgnore, error) {
	giPath := filepath.Join(root, ".gitignore")
	gi, err := ignore.CompileIgnoreFile(giPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("gitignore: %w", err)
	}
	return gi, nil
}

func shouldSkipFile(rel string, gi *ignore.GitIgnore) bool {
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		if _, ok := config.AlwaysIgnore[part]; ok {
			return true
		}
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	if gi != nil && gi.MatchesPath(rel) {
		return true
	}
	return false
}

func isBinary(data []byte) bool {
	n := binaryCheckBytes
	if len(data) < n {
		n = len(data)
	}
	for i := 0; i < n; i++ {
		if data[i] == 0 {
			return true
		}
	}
	return false
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
