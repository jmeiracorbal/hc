package parsers

import (
	"testing"
	"github.com/jmeiracorbal/hc/contract"
)

func TestHomonymousAndNestedDeclarations(t *testing.T) {
	p,err:=New("python"); if err!=nil {t.Fatal(err)}
	source:=[]byte("class A:\n    def run(self):\n        first()\n        def inner():\n            nested()\n        inner()\nclass B:\n    def run(self):\n        second()\n")
	r,err:=p.Parse(source,"pkg/a.py"); if err!=nil {t.Fatal(err)}
	if err=contract.ValidateSource(r,source);err!=nil {t.Fatal(err)}
	byName:=map[string]contract.Symbol{}
	var runs []contract.Symbol
	for _,s:=range r.Symbols {byName[s.Name]=s;if s.Name=="run" {runs=append(runs,s)}}
	if len(runs)!=2 || runs[0].LocalID()==runs[1].LocalID() || runs[0].ParentID==runs[1].ParentID {t.Fatalf("runs=%+v",runs)}
	if byName["inner"].Kind!="function" || byName["inner"].ParentID!=runs[0].LocalID() {t.Fatalf("inner=%+v",byName["inner"])}
	want:=map[string]string{"first":runs[0].LocalID(),"second":runs[1].LocalID(),"nested":byName["inner"].LocalID()}
	for _,ref:=range r.Refs {if id,ok:=want[ref.ToName];ok && ref.Kind==contract.RefCalls {if ref.FromID!=id {t.Fatalf("ref=%+v",ref)};delete(want,ref.ToName)}}
	if len(want)!=0 {t.Fatalf("missing refs=%v",want)}
}

func TestGoTypesImportsAndCallSites(t *testing.T) {
	p,err:=New("go");if err!=nil{t.Fatal(err)}
	source:=[]byte("package pkg\nimport (\n f \"fmt\"\n \"os\"\n)\ntype T struct{}\ntype I interface{ Run() }\nfunc (t *T) Run(){ target(); target(); f.Println() }\nfunc target(){}\n")
	r,err:=p.Parse(source,"pkg/a.go");if err!=nil{t.Fatal(err)}
	if err=contract.ValidateSource(r,source);err!=nil{t.Fatal(err)}
	kinds:=map[string]string{};for _,s:=range r.Symbols {kinds[s.Name]=s.Kind}
	if kinds["T"]!="struct"||kinds["I"]!="interface"||r.Module!="pkg/pkg" {t.Fatalf("types=%v module=%s",kinds,r.Module)}
	imports,calls:=0,0;columns:=map[int]bool{}
	for _,ref:=range r.Refs {if ref.Kind==contract.RefImports {imports++;if ref.ToName=="fmt" && ref.Alias!="f" {t.Fatal("missing alias")}};if ref.Kind==contract.RefCalls && ref.ToName=="target" {calls++;columns[ref.ColumnStart]=true}}
	if imports!=2||calls!=2||len(columns)!=2 {t.Fatalf("imports=%d calls=%d columns=%v",imports,calls,columns)}
}

func TestOtherBuiltinsShareContract(t *testing.T) {
	for _,tc:=range []struct{lang,path,source string}{
		{"javascript","a.js","class A { run() { return work(); } } const x = () => work();"},
		{"typescript","a.ts","interface A { run(): void; } function x(){ work(); }"},
		{"tsx","a.tsx","function X(){ return <div/>; }"},
		{"rust","a.rs","struct A; impl A { fn run(&self) { work(); } } fn work() {}"},
	} {t.Run(tc.lang,func(t *testing.T){p,e:=New(tc.lang);if e!=nil{t.Fatal(e)};r,e:=p.Parse([]byte(tc.source),tc.path);if e!=nil{t.Fatal(e)};if e=contract.ValidateSource(r,[]byte(tc.source));e!=nil{t.Fatal(e)};if len(r.Symbols)==0{t.Fatal("no declarations")}})}
}
