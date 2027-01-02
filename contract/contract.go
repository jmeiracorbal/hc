// Package contract defines the shared, CGO-free language analyzer protocol.
package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"errors"
	"fmt"
	"strings"
)

const (
	Version = 2
	WASM = "wasm/v2"
	PlatformWASI = "wasm32/wasi"
	RefCalls = "calls"
	RefContains = "contains"
	RefImports = "imports"
	TargetName = "name"
	TargetQualified = "qualified"
	TargetReceiver = "receiver"
	Resolved = "resolved"
	Unresolved = "unresolved"
	Ambiguous = "ambiguous"
	TargetUnknown = "unknown"
	TargetDeclaration = "declaration"
	TargetModule = "module"
)

// Range uses one-based byte columns and lines, with an exclusive end.
type Range struct {
	LineStart int `json:"line_start"`
	ColumnStart int `json:"column_start"`
	LineEnd int `json:"line_end"`
	ColumnEnd int `json:"column_end"`
}

func (r Range) valid() bool {
	return r.LineStart > 0 && r.ColumnStart > 0 && r.LineEnd > 0 && r.ColumnEnd > 0 &&
		(r.LineEnd > r.LineStart || (r.LineEnd == r.LineStart && r.ColumnEnd > r.ColumnStart))
}

func (r Range) contains(other Range) bool {
	return (r.LineStart < other.LineStart || (r.LineStart == other.LineStart && r.ColumnStart <= other.ColumnStart)) &&
		(r.LineEnd > other.LineEnd || (r.LineEnd == other.LineEnd && r.ColumnEnd >= other.ColumnEnd))
}

// Symbol identifies a declaration or import occurrence. ParentID names an exact
// lexical declaration within this result. Receiver describes a detached receiver.
type Symbol struct {
	Range
	Name string `json:"name"`
	Kind string `json:"kind"`
	Signature string `json:"signature,omitempty"`
	Docstring string `json:"docstring,omitempty"`
	ParentID string `json:"parent_id,omitempty"`
	Receiver string `json:"receiver,omitempty"`
	Exported bool `json:"exported,omitempty"`
}

func (s Symbol) LocalID() string {
	return fmt.Sprintf("%q:%q:%d:%d:%d:%d", s.Kind, s.Name, s.LineStart, s.ColumnStart, s.LineEnd, s.ColumnEnd)
}

// Identity scopes a declaration to its project, language, module and source file.
func Identity(project, language, module, path, localID string) string {
	var payload strings.Builder
	for _, part := range []string{project,language,module,path,localID} {
		payload.WriteString(strconv.Itoa(len(part)))
		payload.WriteByte(':')
		payload.WriteString(part)
	}
	digest := sha256.Sum256([]byte(payload.String()))
	return hex.EncodeToString(digest[:])
}

// ModuleIdentity identifies a project-scoped language module independently of its files.
func ModuleIdentity(project, language, module string) string {
	return Identity(project, language, module, "", "")
}

// FromID is empty only for module-level occurrences; TargetID is required for
// containment. Name references are syntactic, not resolved graph edges.
type Ref struct {
	Range
	Kind string `json:"kind"`
	FromID string `json:"from_id,omitempty"`
	TargetKind string `json:"target_kind"`
	TargetID string `json:"target_id,omitempty"`
	ToName string `json:"to_name"`
	ToQualifier string `json:"to_qualifier,omitempty"`
	Expression string `json:"expression"`
	Alias string `json:"alias,omitempty"`
}

type ParseResult struct {
	Version int `json:"version"`
	Module string `json:"module"`
	Symbols []Symbol `json:"symbols"`
	Refs []Ref `json:"refs"`
	Error string `json:"error,omitempty"`
}

type Parser interface {
	Parse(source []byte, path string) (ParseResult, error)
}

func ValidateParseResult(r ParseResult) error {
	if r.Version != Version {
		return fmt.Errorf("parser contract version %d required, got %d", Version, r.Version)
	}
	if r.Error != "" { return errors.New(r.Error) }
	if strings.TrimSpace(r.Module) == "" { return errors.New("source module is required") }
	symbols := make(map[string]Symbol, len(r.Symbols))
	for i, s := range r.Symbols {
		if strings.TrimSpace(s.Name) == "" || !s.Range.valid() {
			return fmt.Errorf("symbol[%d]: name and valid source range required", i)
		}
		switch s.Kind {
		case "function", "method", "class", "import", "type", "interface", "struct", "enum", "module", "trait":
		default: return fmt.Errorf("symbol[%d]: unsupported kind %q", i, s.Kind)
		}
		id := s.LocalID()
		if _, exists := symbols[id]; exists { return fmt.Errorf("symbol[%d]: duplicate declaration %s", i, id) }
		symbols[id] = s
	}
	for id, s := range symbols {
		if s.ParentID == "" { continue }
		parent, ok := symbols[s.ParentID]
		if !ok || id == s.ParentID || parent.Range == s.Range || !parent.Range.contains(s.Range) {
			return fmt.Errorf("symbol %s: invalid lexical parent %q", id, s.ParentID)
		}
	}
	seen := map[Ref]struct{}{}
	parents := map[string]string{}
	for i, ref := range r.Refs {
		if !ref.Range.valid() || strings.TrimSpace(ref.ToName) == "" || strings.TrimSpace(ref.Expression) == "" {
			return fmt.Errorf("ref[%d]: target, expression and valid source range required", i)
		}
		if _, exists := seen[ref]; exists { return fmt.Errorf("ref[%d]: duplicate occurrence", i) }
		seen[ref] = struct{}{}
		if ref.FromID != "" {
			from, ok := symbols[ref.FromID]
			if !ok || !from.Range.contains(ref.Range) { return fmt.Errorf("ref[%d]: invalid source declaration", i) }
		}
		if ref.Kind != RefContains {
			for id, declaration := range symbols {
				if declaration.Kind == "import" || !declaration.Range.contains(ref.Range) {
					continue
				}
				if ref.FromID == "" {
					return fmt.Errorf("ref[%d]: missing source declaration", i)
				}
				from := symbols[ref.FromID]
				if id != ref.FromID && from.Range != declaration.Range && from.Range.contains(declaration.Range) {
					return fmt.Errorf("ref[%d]: source declaration is not the innermost scope", i)
				}
			}
		}
		switch ref.Kind {
		case RefCalls:
			if ref.TargetKind == TargetDeclaration {
				target,ok := symbols[ref.TargetID]
				if !ok || target.Name != ref.ToName || ref.ToQualifier != "" || ref.Alias != "" {
					return fmt.Errorf("ref[%d]: invalid declaration target", i)
				}
			} else if (ref.TargetKind != TargetName && ref.TargetKind != TargetUnknown && ref.TargetKind != TargetQualified && ref.TargetKind != TargetReceiver) || ref.TargetID != "" || ref.Alias != "" ||
				(ref.TargetKind == TargetName && ref.ToQualifier != "") ||
				((ref.TargetKind == TargetQualified || ref.TargetKind == TargetReceiver) && ref.ToQualifier == "") {
				return fmt.Errorf("ref[%d]: invalid syntactic call target", i)
			}
		case RefContains:
			target, ok := symbols[ref.TargetID]
			if ref.TargetKind != TargetDeclaration || !ok || ref.FromID == "" || target.ParentID != ref.FromID ||
				target.Name != ref.ToName || target.Range != ref.Range { return fmt.Errorf("ref[%d]: invalid containment", i) }
			if _, exists := parents[ref.TargetID]; exists { return fmt.Errorf("ref[%d]: duplicate containment", i) }
			parents[ref.TargetID] = ref.FromID
		case RefImports:
			if ref.TargetKind != TargetModule || ref.TargetID != "" { return fmt.Errorf("ref[%d]: invalid module import", i) }
		default: return fmt.Errorf("ref[%d]: unsupported kind %q", i, ref.Kind)
		}
	}
	for id, sym := range symbols {
		if sym.ParentID != "" && parents[id] != sym.ParentID { return fmt.Errorf("symbol %s: missing containment", id) }
	}
	return nil
}

// ValidateSource checks the protocol and bounds against actual source bytes.
func ValidateSource(r ParseResult, source []byte) error {
	if err := ValidateParseResult(r); err != nil { return err }
	lines := strings.Split(string(source), "\n")
	check := func(r Range) bool {
		return r.LineStart <= len(lines) && r.LineEnd <= len(lines) &&
			r.ColumnStart <= len(lines[r.LineStart-1])+1 && r.ColumnEnd <= len(lines[r.LineEnd-1])+1
	}
	for i, s := range r.Symbols { if !check(s.Range) { return fmt.Errorf("symbol[%d]: range outside source", i) } }
	for i, ref := range r.Refs { if !check(ref.Range) { return fmt.Errorf("ref[%d]: range outside source", i) } }
	return nil
}
