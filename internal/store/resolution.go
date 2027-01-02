package store

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jmeiracorbal/hc/contract"
	"github.com/jmeiracorbal/hc/internal/persistence/dbgen"
)

// A module is identified by the contract, never by a matching basename.
type moduleKey struct { language, name string }
type scopeKey struct { module moduleKey; parent string }
type bindingKey struct { file int64; parent,name string }
type importBinding struct { target moduleKey; state string; member string }
type resolution struct { symbol int64; module moduleKey; state string }

type graphResolver struct {
	files map[int64]dbgen.File
	modules map[moduleKey][]dbgen.File
	symbols map[int64]SymbolRow
	identities map[string]SymbolRow
	scopes map[scopeKey]map[string][]SymbolRow
	bindings map[bindingKey][]importBinding
	receivers map[scopeKey]map[string][]SymbolRow
	importModules map[moduleKey][]moduleKey
}

func key(f dbgen.File) moduleKey {return moduleKey{f.Language.String,f.Module}}

func newGraphResolver(files []dbgen.File, symbols []dbgen.ListResolutionSymbolsRow) *graphResolver {
	g:= &graphResolver{
		files:map[int64]dbgen.File{},modules:map[moduleKey][]dbgen.File{},
		symbols:map[int64]SymbolRow{},identities:map[string]SymbolRow{},
		scopes:map[scopeKey]map[string][]SymbolRow{},bindings:map[bindingKey][]importBinding{},
		receivers:map[scopeKey]map[string][]SymbolRow{},importModules:map[moduleKey][]moduleKey{},
	}
	for _,f:=range files {
		g.files[f.ID]=f
		k:=key(f)
		if len(g.modules[k])==0 {
			if f.Language.String=="go" {
				importPath,pkg,ok:=strings.Cut(f.Module,"#")
				if ok && !strings.HasSuffix(pkg,"_test") {
					g.importModules[moduleKey{"go",importPath}]=append(g.importModules[moduleKey{"go",importPath}],k)
				}
			} else {
				g.importModules[k]=append(g.importModules[k],k)
			}
		}
		g.modules[k]=append(g.modules[k],f)
	}
	for _,row:=range symbols {
		s:=symbolRow(dbgen.SymbolsByFileRow(row))
		g.symbols[s.ID]=s
		g.identities[s.CanonicalID]=s
		if s.Kind=="import" {continue}
		k:=scopeKey{moduleKey{s.Language,s.Module},s.ParentIdentity}
		if s.Kind=="method" && s.ParentIdentity=="" && s.Receiver!="" {
			rk:=scopeKey{k.module,s.Receiver}
			if g.receivers[rk]==nil {g.receivers[rk]=map[string][]SymbolRow{}}
			g.receivers[rk][s.Name]=append(g.receivers[rk][s.Name],s)
			continue
		}
		if g.scopes[k]==nil {g.scopes[k]=map[string][]SymbolRow{}}
		g.scopes[k][s.Name]=append(g.scopes[k][s.Name],s)
	}
	return g
}

func unknown() resolution {return resolution{state:contract.Unresolved}}
func ambiguous() resolution {return resolution{state:contract.Ambiguous}}
func resolved(s SymbolRow) resolution {return resolution{symbol:s.ID,module:moduleKey{s.Language,s.Module},state:contract.Resolved}}
func choose(candidates []SymbolRow) resolution {
	if len(candidates)==0{return unknown()}
	if len(candidates)!=1{return ambiguous()}
	return resolved(candidates[0])
}

func (g *graphResolver) moduleForImport(f dbgen.File, name string) (moduleKey,string) {
	k:=moduleKey{language:f.Language.String}
	switch k.language {
	case "go":
		k.name=name
	case "python":
		relative:=len(name)-len(strings.TrimLeft(name,"."))
		suffix:=strings.ReplaceAll(name[relative:],".","/")
		if relative==0 { k.name=suffix } else {
			base:=path.Dir(f.Path)
			for i:=1;i<relative;i++ {
				if base=="." {return moduleKey{},contract.Unresolved}
				base=path.Dir(base)
			}
			k.name=path.Join(base,suffix)
		}
	case "javascript","typescript","tsx":
		if !strings.HasPrefix(name,"./")&&!strings.HasPrefix(name,"../"){return moduleKey{},contract.Unresolved}
		k.name=path.Clean(path.Join(path.Dir(f.Path),name))
		if k.name==".."||strings.HasPrefix(k.name,"../"){return moduleKey{},contract.Unresolved}
	default:
		// Extension-defined imports are only linked when the contract supplies
		// the exact module name, with no language-specific guesses.
		k.name=name
	}
	targets:=g.importModules[k]
	if len(targets)>1 {return moduleKey{},contract.Ambiguous}
	if len(targets)==0 {return moduleKey{},contract.Unresolved}
	target:=targets[0]
	if target.language!="go"&&len(g.modules[target])!=1 {return moduleKey{},contract.Ambiguous}
	return target,contract.Resolved
}

func (g *graphResolver) sourceParent(e dbgen.Edge) string {
	if e.FromSymbolID.Valid { return g.symbols[e.FromSymbolID.Int64].CanonicalID }
	return ""
}

func (g *graphResolver) addImport(e dbgen.Edge) resolution {
	f:=g.files[e.FromFileID]
	target,state:=g.moduleForImport(f,e.ToName)
	member:=e.ToQualifier.String
	alias:=e.Alias.String
	if alias=="" {
		switch f.Language.String {
		case "python":
			if member!="" {alias=member} else {alias=e.ToName}
		case "go":
			if state==contract.Resolved {
				_,alias,_=strings.Cut(target.name,"#")
			} else {alias=path.Base(e.ToName)}
		}
	}
	if alias!=""&&alias!="*"&&alias!="."&&alias!="_" {
		b:=bindingKey{e.FromFileID,g.sourceParent(e),alias}
		g.bindings[b]=append(g.bindings[b],importBinding{target,state,member})
	}
	return resolution{module:target,state:state}
}

func (g *graphResolver) lookupBinding(bindings []importBinding, member string, qualified bool) resolution {
	if len(bindings)!=1 {return ambiguous()}
	b:=bindings[0]
	if b.state!=contract.Resolved{return resolution{state:b.state}}
	if qualified {
		if b.member!="" {return unknown()}
	} else {
		if b.member=="" {return unknown()}
		member=b.member
	}
	var candidates []SymbolRow
	for _,s:=range g.scopes[scopeKey{b.target,""}][member] {
		switch b.target.language {
		case "go":
			first,_:=utf8.DecodeRuneInString(s.Name)
			if !unicode.IsUpper(first){continue}
		case "javascript","typescript","tsx":
			if !s.Exported {continue}
		}
		candidates=append(candidates,s)
	}
	return choose(candidates)
}

func (g *graphResolver) receiverType(source SymbolRow) resolution {
	if source.Receiver==""||source.Kind!="method"||source.ParentIdentity!="" {return unknown()}
	k:=moduleKey{source.Language,source.Module}
	var types []SymbolRow
	for _,candidate:=range g.scopes[scopeKey{k,""}][source.Receiver] {
		switch candidate.Kind {case "type","struct","class","enum":types=append(types,candidate)}
	}
	return choose(types)
}

func (g *graphResolver) receiver(e dbgen.Edge,f dbgen.File) resolution {
	if !e.FromSymbolID.Valid {return unknown()}
	source:=g.symbols[e.FromSymbolID.Int64]
	if source.Kind!="method" {return unknown()}
	k:=key(f)
	if source.ParentIdentity!="" {
		parent,ok:=g.identities[source.ParentIdentity]
		if !ok||parent.Name!=e.ToQualifier.String{return unknown()}
		return choose(g.scopes[scopeKey{k,parent.CanonicalID}][e.ToName])
	}
	if source.Receiver==""||source.Receiver!=e.ToQualifier.String{return unknown()}
	owner:=g.receiverType(source)
	if owner.state!=contract.Resolved{return owner}
	return choose(g.receivers[scopeKey{k,source.Receiver}][e.ToName])
}

func (g *graphResolver) call(e dbgen.Edge) resolution {
	f:=g.files[e.FromFileID]
	if f.Language.String!="go"&&len(g.modules[key(f)])>1{return ambiguous()}
	if e.TargetKind==contract.TargetDeclaration {
		if target,ok:=g.symbols[e.ToSymbolID.Int64]; e.ToSymbolID.Valid&&ok&&target.FileID==f.ID {return resolved(target)}
		return unknown()
	}
	if e.TargetKind==contract.TargetReceiver {return g.receiver(e,f)}
	if e.TargetKind!=contract.TargetName&&e.TargetKind!=contract.TargetQualified {return unknown()}
	qualified:=e.TargetKind==contract.TargetQualified
	name:=e.ToName
	if qualified {name=e.ToQualifier.String}
	parent:=g.sourceParent(e)
	for {
		// Python class bodies do not provide enclosing lexical bindings to methods.
		skipClass:=parent!=""&&f.Language.String=="python"&&g.identities[parent].Kind=="class"
		if !skipClass {
			bindings:=g.bindings[bindingKey{f.ID,parent,name}]
			decls:=g.scopes[scopeKey{key(f),parent}][name]
			if len(bindings)>0 {
				if len(decls)>0{return ambiguous()}
				return g.lookupBinding(bindings,e.ToName,qualified)
			}
			if len(decls)>0 {
				if qualified{return unknown()}
				return choose(decls)
			}
		}
		if parent=="" {break}
		parent=g.identities[parent].ParentIdentity
	}
	return unknown()
}

// resolveAllEdges publishes the graph evidence and explicit resolution state
// in the same transaction as the source snapshots.
func (s *indexWriter) resolveAllEdges() error {
	if err:=s.requireProject();err!=nil{return err}
	q:=s.queries()
	ctx:=context.Background()
	files,err:=q.ListFiles(ctx,dbgen.ListFilesParams{ProjectID:s.projectID})
	if err!=nil{return err}
	syms,err:=q.ListResolutionSymbols(ctx,dbgen.ListResolutionSymbolsParams{ProjectID:s.projectID})
	if err!=nil{return err}
	refs,err:=q.ListReferences(ctx,dbgen.ListReferencesParams{ProjectID:s.projectID})
	if err!=nil{return err}
	g:=newGraphResolver(files,syms)
	for _,row:=range syms {
		s:=g.symbols[row.ID]
		if s.Kind!="method"||s.ParentIdentity!=""||s.Receiver==""{continue}
		owner:=g.receiverType(s)
		identity:=sql.NullString{}
		if owner.state==contract.Resolved{identity=nullableText(g.symbols[owner.symbol].CanonicalID)}
		if err:=q.SetReceiverIdentity(ctx,dbgen.SetReceiverIdentityParams{ID:s.ID,ReceiverIdentity:identity});err!=nil{return err}
	}
	write:=func(e dbgen.Edge,r resolution) error {
		module:=sql.NullString{}
		if r.state==contract.Resolved {
			module=nullableText(contract.ModuleIdentity(s.projectID,r.module.language,r.module.name))
		}
		return q.SetReferenceResolution(ctx,dbgen.SetReferenceResolutionParams{
			ID:e.ID,ToSymbolID:sql.NullInt64{Int64:r.symbol,Valid:r.symbol!=0},TargetModule:module,Resolution:r.state,
		})
	}
	for _,e:=range refs {
		if _,ok:=g.files[e.FromFileID];!ok{return fmt.Errorf("reference %d has no source file",e.ID)}
		if e.FromSymbolID.Valid { if source,ok:=g.symbols[e.FromSymbolID.Int64];!ok||source.FileID!=e.FromFileID{return fmt.Errorf("reference %d has invalid source declaration",e.ID)} }
		if e.Kind==EdgeImports {if err:=write(e,g.addImport(e));err!=nil{return err}}
	}
	for _,e:=range refs {
		if e.Kind==EdgeCalls {if err:=write(e,g.call(e));err!=nil{return err}}
	}
	return nil
}
