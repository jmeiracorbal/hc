package coco

import (
	"fmt"

	"github.com/jmeiracorbal/hc/contract"
)

// BuiltinPriority is the default priority for built-in language cocos.
const BuiltinPriority = 0

// Coco extracts symbols/refs for one or more file extensions.
type Coco interface {
	ID() string
	Language() string
	Extensions() []string
	Priority() int
	contract.Parser
}

// Pins selects cocos for a project (from hc.toml).
type Pins struct {
	Cocos         []string          // preferred coco ids (order = preference)
	ExtensionPins map[string]string // ".java" -> "acme/java-springboot"
}

// ParseAndValidate runs coco.Parse and enforces the contract.
func ParseAndValidate(c Coco, source []byte, path string) (contract.ParseResult, error) {
	if c == nil {
		return contract.ParseResult{}, fmt.Errorf("coco is required")
	}
	res, err := c.Parse(source, path)
	if err != nil {
		return contract.ParseResult{}, err
	}
	if err := contract.ValidateSource(res, source); err != nil {
		return contract.ParseResult{}, fmt.Errorf("coco %s: %w", c.ID(), err)
	}
	return res, nil
}
