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
	module := file
	if p.language == "python" {
		module = strings.TrimSuffix(file, path.Ext(file))
		if path.Base(module) == "__init__" { module = path.Dir(module) }
	}
	if p.language == "go" {
		pkg := childOfKind(root, "package_clause")
		name := childOfKind(pkg, "package_identifier")
		if name == nil { return contract.ParseResult{}, fmt.Errorf("package name missing in %s", file) }
		module = path.Join(path.Dir(file), text(name, source))
	}
	w := walker{language: p.language, source: source, result: contract.ParseResult{Version: contract.Version, Module: module}}
	w.visit(root, scope{blocked:w.bindings(root,nil)})
	return w.result, nil
}

type scope struct { id, kind, name, receiver, receiverVar string; blocked map[string]bool }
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
		Docstring: w.docstring(n), ParentID: parent.id, Receiver: receiver, Exported:w.exported(n)}
	w.result.Symbols = append(w.result.Symbols,s)
	id := s.LocalID()
	if parent.id != "" {
		w.result.Refs = append(w.result.Refs, contract.Ref{Range: s.Range, Kind: contract.RefContains,
			FromID: parent.id, TargetKind: contract.TargetDeclaration, TargetID: id, ToName: name, Expression: name})
	}
	return scope{id: id, kind: kind, name: name, receiver: receiver, receiverVar: receiverVar, blocked:w.bindings(n,parent.blocked)}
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
		} else { w.javascriptImport(n,current) }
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
		if declaration == "method" && receiver == "" && methodScope(current) { receiver = current.name }
		if w.language == "python" && declaration == "method" && (n.Parent()==nil||n.Parent().Kind()!="decorated_definition") {
			if params:=n.ChildByFieldName("parameters");params!=nil&&params.NamedChildCount()>0 {
				first:=params.NamedChild(0)
				if first.Kind()=="identifier" {receiverVar=text(first,w.source)}
				if body:=n.ChildByFieldName("body");body!=nil&&w.bindings(body,nil)[receiverVar]{receiverVar=""}
			}
		}
		next := w.declare(n,name,declaration,w.signature(n),current,receiver,receiverVar)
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
	case "identifier","property_identifier","field_identifier":
		if !current.blocked[raw] {target=contract.TargetName}
	case "attribute":
		name=w.field(f,"attribute")
		obj:=w.field(f,"object")
		if current.receiverVar!=""&&obj==current.receiverVar&&current.receiver!="" {
			qualifier=current.receiver;target=contract.TargetReceiver
		} else if obj!=""&&!current.blocked[strings.Split(obj,".")[0]] {
			qualifier=obj;target=contract.TargetQualified
		}
	case "member_expression":
		name=w.field(f,"property")
		obj:=w.field(f,"object")
		if obj=="this"&&current.receiver!="" {
			qualifier=current.receiver;target=contract.TargetReceiver
		} else if obj!=""&&!current.blocked[strings.Split(obj,".")[0]] {
			qualifier=obj;target=contract.TargetQualified
		}
	case "selector_expression":
		name=w.field(f,"field")
		obj:=w.field(f,"operand")
		if current.receiverVar!=""&&obj==current.receiverVar&&current.receiver!="" {
			qualifier=current.receiver;target=contract.TargetReceiver
		} else if obj!=""&&!current.blocked[strings.Split(obj,".")[0]] {
			qualifier=obj;target=contract.TargetQualified
		}
	case "field_expression":
		name=w.field(f,"field")
		if w.field(f,"value")=="self"&&current.receiver!="" {
			qualifier=current.receiver;target=contract.TargetReceiver
		}
	case "scoped_identifier":
		name=w.field(f,"name")
	}
	if name=="" {name=raw;qualifier="";target=contract.TargetUnknown}
	if raw=="" {return}
	w.result.Refs=append(w.result.Refs,contract.Ref{Range:span(n),Kind:contract.RefCalls,FromID:current.id,
		TargetKind:target,ToName:name,ToQualifier:qualifier,Expression:raw})
}

// javascriptImport extracts the syntactic bindings of a module import. A
// default export is retained as "default", not guessed from a file name.
func (w *walker) javascriptImport(n *sitter.Node,current scope) {
	module:=strings.Trim(w.field(n,"source"),"'\"")
	clause:=childOfKind(n,"import_clause")
	if clause==nil {w.importRef(n,current,module,"","");return}
	for i:=uint(0);i<clause.NamedChildCount();i++ {
		c:=clause.NamedChild(i)
		switch c.Kind() {
		case "identifier":w.importRef(c,current,module,"default",text(c,w.source))
		case "namespace_import":
			alias:=c.NamedChild(c.NamedChildCount()-1)
			w.importRef(c,current,module,"",text(alias,w.source))
		case "named_imports":
			for j:=uint(0);j<c.NamedChildCount();j++ {
				spec:=c.NamedChild(j)
				if spec.Kind()=="import_specifier" {
					name:=w.field(spec,"name");alias:=w.field(spec,"alias")
					if alias=="" {alias=name}
					w.importRef(spec,current,module,name,alias)
				}
			}
		}
	}
}

// bindings marks parameters and variable bindings whose values are not
// represented by declarations in the graph. They can shadow a callable;
// a call through such a binding must not become a name-based edge.
func (w *walker) bindings(root *sitter.Node,inherited map[string]bool) map[string]bool {
	blocked:=make(map[string]bool,len(inherited))
	for name:=range inherited {blocked[name]=true}
	var names func(*sitter.Node)
	names=func(n *sitter.Node){
		if n==nil {return}
		switch n.Kind(){
		case "identifier","shorthand_property_identifier_pattern":blocked[text(n,w.source)]=true;return
		case "attribute","member_expression","selector_expression","field_expression","subscript","index_expression","type_identifier":return
		case "typed_parameter","typed_default_parameter","default_parameter","assignment_pattern","required_parameter","optional_parameter","parameter":
			if left:=n.ChildByFieldName("name");left!=nil {names(left)} else if left:=n.ChildByFieldName("pattern");left!=nil {names(left)} else {names(n.NamedChild(0))}
			return
		case "parameter_declaration","variadic_parameter_declaration":
			for i:=uint(0);i<n.NamedChildCount();i++ {c:=n.NamedChild(i);if c.Kind()=="identifier"{names(c)}}
			return
		}
		for i:=uint(0);i<n.NamedChildCount();i++{names(n.NamedChild(i))}
	}
	if params:=root.ChildByFieldName("parameters");params!=nil {names(params)}
	var scan func(*sitter.Node)
	scan=func(n *sitter.Node){
		if n==nil{return}
		switch n.Kind(){
		case "function_declaration","function_definition","function_item","method_declaration","method_definition","class_definition","class_declaration","abstract_class_declaration","arrow_function","function_expression","lambda":
			if n.Id()!=root.Id(){return}
		case "assignment","augmented_assignment","assignment_expression","assignment_statement","short_var_declaration","for_statement","for_in_statement":
			names(n.ChildByFieldName("left"))
		case "variable_declarator":
			v:=n.ChildByFieldName("value")
			if v==nil||(v.Kind()!="arrow_function"&&v.Kind()!="function_expression"){names(n.ChildByFieldName("name"))}
		case "var_spec","const_spec":
			for i:=uint(0);i<n.NamedChildCount();i++ {c:=n.NamedChild(i);if c.Kind()=="identifier"{names(c)}}
		case "let_declaration":
			names(n.ChildByFieldName("pattern"))
		}
		for i:=uint(0);i<n.NamedChildCount();i++{scan(n.NamedChild(i))}
	}
	scan(root)
	return blocked
}

func (w *walker) exported(n *sitter.Node) bool {
	switch w.language {
	case "javascript","typescript","tsx":
		parent:=n.Parent()
		// Variable declarations have an intervening lexical_declaration.
		if parent!=nil&&(parent.Kind()=="lexical_declaration"||parent.Kind()=="variable_declaration"){parent=parent.Parent()}
		return parent!=nil&&parent.Kind()=="export_statement"&&!strings.HasPrefix(strings.TrimSpace(text(parent,w.source)),"export default")
	}
	return false
}
