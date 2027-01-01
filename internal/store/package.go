package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

// PackageEntry is one symbol under a directory prefix, with call fan-in.
type PackageEntry struct {
	Symbol SymbolRow
	FanIn  int
}

// PackageOutline is the compact map of a directory / package.
type PackageOutline struct {
	Dir       string
	FileCount int
	Entries   []PackageEntry
}

// PackageOutline returns symbols under dir (path == dir or path has dir/ prefix).
// dir is required and must be non-empty after trimming a single trailing slash.
func (s *Store) PackageOutline(dir string) (*PackageOutline, error) {
	if err := s.requireProject(); err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, fmt.Errorf("dir is required")
	}
	if strings.HasSuffix(dir, "/") {
		dir = strings.TrimSuffix(dir, "/")
		if dir == "" {
			return nil, fmt.Errorf("dir is required")
		}
	}

	rows, err := s.queries().SymbolsInDirectory(context.Background(), dbgen.SymbolsInDirectoryParams{ProjectID: s.projectID, Directory: dir})
	if err != nil {
		return nil, err
	}

	files := map[string]struct{}{}
	out := &PackageOutline{Dir: dir, Entries: make([]PackageEntry, 0, len(rows))}
	for _, r := range rows {
		sym := symbolRow(r.ID, r.FileID, r.Name, r.Kind, r.LineStart, r.LineEnd, r.Signature, r.Docstring, r.ParentName, r.Path, r.Language,r.CanonicalID,r.ColumnStart,r.ColumnEnd,r.ParentIdentity,r.Receiver,r.Module)
		files[sym.Path] = struct{}{}
		fanIn, err := s.FanInCount(sym)
		if err != nil {
			return nil, err
		}
		out.Entries = append(out.Entries, PackageEntry{Symbol: sym, FanIn: fanIn})
	}
	out.FileCount = len(files)
	return out, nil
}
