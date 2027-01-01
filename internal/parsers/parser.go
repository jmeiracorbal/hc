// Package parsers implements the shared analyzer contract using tree-sitter.
package parsers

import (
	"fmt"
	"path"
	"strings"
	"unsafe"

	"github.com/jmeiracorbal/hc/contract"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treego "github.com/tree-sitter/tree-sitter-go/bindings/go"
	treejs "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	treepy "github.com/tree-sitter/tree-sitter-python/bindings/go"
	treerust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	treets "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

type parser struct {
	language string
	grammar *sitter.Language
}

func New(language string) (contract.Parser, error) {
	var ptr unsafe.Pointer
	switch language {
	case "go": ptr = treego.Language()
	case "python": ptr = treepy.Language()
	case "javascript": ptr = treejs.Language()
	case "typescript": ptr = treets.LanguageTypescript()
	case "tsx": ptr = treets.LanguageTSX()
	case "rust": ptr = treerust.Language()
	default: return nil, fmt.Errorf("unsupported language %q", language)
	}
	return &parser{language: language, grammar: sitter.NewLanguage(ptr)}, nil
}

func (p *parser) Parse(source []byte, file string) (contract.ParseResult, error) {
	ts := sitter.NewParser()
	defer ts.Close()
	if err := ts.SetLanguage(p.grammar); err != nil { return contract.ParseResult{}, fmt.Errorf("set language for %s: %w", file, err) }
	tree := ts.Parse(source, nil)
	if tree == nil { return contract.ParseResult{}, fmt.Errorf("failed to parse %s", file) }
	defer tree.Close()
	root := tree.RootNode()
	if root.HasError() { return contract.ParseResult{}, fmt.Errorf("syntax errors in %s", file) }
	module := strings.TrimSuffix(file, path.Ext(file))
	if p.language == "go" {
		pkg := childOfKind(root, "package_clause")
		name := childOfKind(pkg, "package_identifier")
		if name == nil { return contract.ParseResult{}, fmt.Errorf("package name missing in %s", file) }
		module = path.Join(path.Dir(file), text(name, source))
	}
	w := walker{language: p.language, source: source, result: contract.ParseResult{Version: contract.Version, Module: module}}
	w.visit(root, scope{})
	return w.result, nil
}

type scope struct { id, kind, name, receiver, receiverVar string }
type walker struct { language string; source []byte; result contract.ParseResult }

func text(n *sitter.Node, source []byte) string {
	if n == nil { return "" }
	return string(source[n.StartByte():n.EndByte()])
}

func childOfKind(n *sitter.Node, kind string) *sitter.Node {
	if n == nil { return nil }
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c != nil && c.Kind() == kind { return c }
	}
	return nil
}

func span(n *sitter.Node) contract.Range {
	a, b := n.StartPosition(), n.EndPosition()
	return contract.Range{LineStart: int(a.Row)+1, ColumnStart: int(a.Column)+1, LineEnd: int(b.Row)+1, ColumnEnd: int(b.Column)+1}
}

func (w *walker) field(n *sitter.Node, key string) string {
	if n == nil { return "" }
	return text(n.ChildByFieldName(key), w.source)
}

func (w *walker) signature(n *sitter.Node) string {
	body := n.ChildByFieldName("body")
	if body == nil { return strings.TrimSpace(text(n,w.source)) }
	return strings.TrimSpace(string(w.source[n.StartByte():body.StartByte()]))
}

func (w *walker) docstring(n *sitter.Node) string {
	if w.language == "python" {
		body := n.ChildByFieldName("body")
		if body != nil && body.NamedChildCount() > 0 {
			first := body.NamedChild(0)
			if first != nil && first.Kind() == "expression_statement" {
				value := first.NamedChild(0)
				if value != nil && value.Kind() == "string" { return strings.Trim(text(value,w.source), "'\"") }
			}
		}
	}
	if w.language == "rust" {
		var docs []string
		parent := n.Parent()
		if parent == nil { return "" }
		for i:=uint(0);i<parent.NamedChildCount();i++ {
			if parent.NamedChild(i).Id()!=n.Id() {continue}
			for j:=int(i)-1;j>=0;j-- {
				prev:=parent.NamedChild(uint(j))
				if prev.Kind()!="line_comment" {break}
				raw:=text(prev,w.source)
				if !strings.HasPrefix(raw,"///") {break}
				docs=append([]string{strings.TrimSpace(raw[3:])},docs...)
			}
			break
		}
		return strings.Join(docs," ")
	}
	return ""
}

func (w *walker) declare(n *sitter.Node, name, kind, signature string, parent scope, receiver, receiverVar string) scope {
	s := contract.Symbol{Range: span(n), Name: name, Kind: kind, Signature: signature,
		Docstring: w.docstring(n), ParentID: parent.id, Receiver: receiver}
	w.result.Symbols = append(w.result.Symbols,s)
	id := s.LocalID()
	if parent.id != "" {
		w.result.Refs = append(w.result.Refs, contract.Ref{Range: s.Range, Kind: contract.RefContains,
			FromID: parent.id, TargetKind: contract.TargetDeclaration, TargetID: id, ToName: name, Expression: name})
	}
	return scope{id: id, kind: kind, name: name, receiver: receiver, receiverVar: receiverVar}
}

func (w *walker) children(n *sitter.Node, current scope) {
	for i := uint(0); i < n.NamedChildCount(); i++ { w.visit(n.NamedChild(i), current) }
}

func methodScope(s scope) bool { return s.kind == "class" || s.kind == "interface" || s.kind == "trait" || s.kind == "impl" }

func (w *walker) visit(n *sitter.Node, current scope) {
	if n == nil { return }
	var declaration string
	name := w.field(n,"name")
	receiver, receiverVar := "", ""
	switch n.Kind() {
	case "function_declaration", "function_definition", "function_item":
		declaration = "function"
		if methodScope(current) { declaration = "method"; if current.kind == "impl" { receiver = current.receiver } }
	case "method_declaration", "method_definition", "method_signature", "function_signature_item":
		declaration = "method"
		if w.language == "go" {
			param := childOfKind(n.ChildByFieldName("receiver"),"parameter_declaration")
			receiver = strings.TrimPrefix(w.field(param,"type"),"*")
			receiverVar = w.field(param,"name")
		}
	case "class_definition", "class_declaration", "abstract_class_declaration": declaration = "class"
	case "interface_declaration": declaration = "interface"
	case "type_alias_declaration", "type_item", "type_alias": declaration = "type"
	case "type_spec":
		declaration = "type"
		if t := n.ChildByFieldName("type"); t != nil {
			switch t.Kind() { case "struct_type": declaration = "struct"; case "interface_type": declaration = "interface" }
		}
	case "struct_item": declaration = "struct"
	case "enum_item", "enum_declaration": declaration = "enum"
	case "trait_item": declaration = "trait"
	case "mod_item", "internal_module": declaration = "module"
	case "impl_item":
		next := current
		next.kind = "impl"
		next.receiver = w.field(n,"type")
		w.children(n,next)
		return
	case "variable_declarator":
		if v := n.ChildByFieldName("value"); v != nil && (v.Kind() == "arrow_function" || v.Kind() == "function_expression") && name != "" {
			next := w.declare(n,name,"function",w.signature(v),current,"","")
			w.children(v,next)
			return
		}
	case "import_spec":
		w.importRef(n,current,strings.Trim(w.field(n,"path"),"\"`"),"",w.field(n,"name"))
		return
	case "import_statement":
		if w.language == "python" {
			for i := uint(0); i < n.NamedChildCount(); i++ { w.pythonImport(n.NamedChild(i),current,"") }
		} else { w.importRef(n,current,strings.Trim(w.field(n,"source"),"'\""),"","") }
		return
	case "import_from_statement":
		module := n.ChildByFieldName("module_name")
		if module != nil {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if c.Id() != module.Id() { w.pythonImport(c,current,text(module,w.source)) }
			}
		}
		return
	case "use_declaration":
		w.importRef(n,current,w.field(n,"argument"),"","")
		return
	case "call", "call_expression": w.call(n,current)
	}
	if declaration != "" && name != "" {
		next := w.declare(n,name,declaration,w.signature(n),current,receiver,receiverVar)
		if declaration == "method" && receiver == "" && methodScope(current) { next.receiver = current.name }
		w.children(n,next)
		return
	}
	w.children(n,current)
}

func (w *walker) pythonImport(n *sitter.Node, current scope, module string) {
	if n == nil { return }
	name, alias := "", ""
	switch n.Kind() {
	case "dotted_name","identifier","wildcard_import": name = text(n,w.source)
	case "aliased_import": name,alias = w.field(n,"name"),w.field(n,"alias")
	default: return
	}
	if module == "" { w.importRef(n,current,name,"",alias) } else { w.importRef(n,current,module,name,alias) }
}

func (w *walker) importRef(n *sitter.Node, current scope, module, member, alias string) {
	if module == "" { return }
	raw := text(n,w.source)
	name := "import " + module
	if member != "" { name += "." + member }
	if alias != "" { name += " as " + alias }
	w.declare(n,name,"import",raw,current,"","")
	w.result.Refs = append(w.result.Refs, contract.Ref{Range: span(n), Kind: contract.RefImports,
		FromID: current.id, TargetKind: contract.TargetModule, ToName: module, ToQualifier: member, Expression: raw, Alias: alias})
}

func (w *walker) call(n *sitter.Node, current scope) {
	f := n.ChildByFieldName("function")
	if f == nil { return }
	raw := text(f,w.source)
	name, qualifier, target := raw, "", contract.TargetUnknown
	switch f.Kind() {
	case "identifier","property_identifier","field_identifier": target = contract.TargetName
	case "attribute":
		name = w.field(f,"attribute")
		if obj := w.field(f,"object"); obj == "self" || obj == "cls" { qualifier = current.receiver; target = contract.TargetName }
	case "member_expression":
		name = w.field(f,"property")
		if w.field(f,"object") == "this" { qualifier = current.receiver; target = contract.TargetName }
	case "selector_expression":
		name = w.field(f,"field")
		if current.receiverVar != "" && w.field(f,"operand") == current.receiverVar { qualifier = current.receiver; target = contract.TargetName }
	case "field_expression":
		name = w.field(f,"field")
		if w.field(f,"value") == "self" { qualifier = current.receiver; target = contract.TargetName }
	case "scoped_identifier": name = w.field(f,"name")
	}
	if name == "" { name = raw; target = contract.TargetUnknown }
	if raw == "" { return }
	if target == contract.TargetName && f.Kind() != "identifier" && f.Kind() != "property_identifier" && f.Kind() != "field_identifier" && qualifier == "" { target = contract.TargetUnknown }
	w.result.Refs = append(w.result.Refs,contract.Ref{Range: span(n),Kind: contract.RefCalls,FromID: current.id,
		TargetKind: target,ToName: name,ToQualifier: qualifier,Expression: raw})
}
