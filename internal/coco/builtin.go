package coco

import (
	"fmt"
	"sync"

	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/parsers"
)

// builtin wraps a tree-sitter Parser as a Coco.
type builtin struct {
	id         string
	language   string
	extensions []string
	priority   int
	contract.Parser
}

func (b *builtin) ID() string           { return b.id }
func (b *builtin) Language() string     { return b.language }
func (b *builtin) Extensions() []string { return append([]string(nil), b.extensions...) }
func (b *builtin) Priority() int        { return b.priority }


var (
	builtinOnce sync.Once
	builtins    []Coco
	builtinErr  error
)

// Builtins returns the built-in language cocos (priority 0).
func Builtins() ([]Coco, error) {
	builtinOnce.Do(func() {
		type spec struct {
			id, lang string
			exts     []string
			
		}
		specs := []spec{
			{"hc/python", "python", []string{".py"}},
			{"hc/javascript", "javascript", []string{".js", ".jsx"}},
			{"hc/typescript", "typescript", []string{".ts"}},
			{"hc/tsx", "tsx", []string{".tsx"}},
			{"hc/rust", "rust", []string{".rs"}},
			{"hc/go", "go", []string{".go"}},
		}
		out := make([]Coco, 0, len(specs))
		for _, s := range specs {
			p, err := parsers.New(s.lang)
			if err != nil {
				builtinErr = fmt.Errorf("builtin %s: %w", s.id, err)
				return
			}
			out = append(out, &builtin{
				id:         s.id,
				language:   s.lang,
				extensions: s.exts,
				priority:   BuiltinPriority,
				Parser:     p,
			})
		}
		builtins = out
	})
	return builtins, builtinErr
}
