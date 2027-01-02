package indexer_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmeiracorbal/hc/internal/config"
	"github.com/jmeiracorbal/hc/internal/indexer"
	"github.com/jmeiracorbal/hc/internal/store"
)

const samplePython = `class Greeter:
    '''A simple greeter.'''
    def greet(self, name: str) -> str:
        '''Return a greeting string.'''
        return f"Hello, {name}!"

def standalone(x: int) -> int:
    '''Double the value.'''
    return x * 2
`

const helperPython = `def normalize(s: str) -> str:
    return s.strip().lower()

def store_city(name: str) -> str:
    return normalize(name)
`

const callerPython = `from src.helper import store_city, normalize

def handle_checkout(city: str) -> str:
    return store_city(city)

def sync_cities(cities: list) -> list:
    out = []
    for c in cities:
        out.append(store_city(c))
    return out
`

func withDataRoot(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	config.SetDataRootForTest(dir)
	config.SetCoreVersion("test")
	t.Cleanup(func() {
		config.SetDataRootForTest("")
		config.SetCoreVersion("")
	})
}

func initProject(t *testing.T, dir string) string {
	t.Helper()
	withDataRoot(t)
	canon, id, dbPath, err := config.InitProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnrollProject(id, canon); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return canon
}

func fixtureDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sample.py"), []byte(samplePython), 0o644); err != nil {
		t.Fatal(err)
	}
	return initProject(t, dir)
}

func graphFixtureDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "helper.py"), []byte(helperPython), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "caller.py"), []byte(callerPython), 0o644); err != nil {
		t.Fatal(err)
	}
	return initProject(t, dir)
}

func openIndexed(t *testing.T, dir string) *store.Store {
	t.Helper()
	_, id, dbPath, err := config.ResolveProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenForProject(dbPath, id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestIndexCreatesSymbols(t *testing.T) {
	dir := fixtureDir(t)
	result, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Indexed != 1 {
		t.Fatalf("indexed=%d want 1", result.Indexed)
	}

	st := openIndexed(t, dir)
	defer st.Close()

	stats, err := st.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 1 || stats.Symbols == 0 {
		t.Fatalf("stats=%+v", stats)
	}

	syms, err := st.LookupSymbol("Greeter")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) == 0 || syms[0].Kind != "class" {
		t.Fatalf("Greeter=%+v", syms)
	}

	syms2, err := st.LookupSymbol("standalone")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms2) == 0 || syms2[0].Kind != "function" {
		t.Fatalf("standalone=%+v", syms2)
	}
}

func TestIncrementalNoChange(t *testing.T) {
	dir := fixtureDir(t)
	r1, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r1.Indexed != 1 {
		t.Fatalf("r1.indexed=%d", r1.Indexed)
	}
	r2, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Indexed != 0 || r2.Skipped != 1 {
		t.Fatalf("r2=%+v", r2)
	}
}

func TestIncrementalChange(t *testing.T) {
	dir := fixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "src", "sample.py")
	if err := os.WriteFile(f, []byte(samplePython+"\ndef extra(): pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r2, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Indexed != 1 || r2.Skipped != 0 {
		t.Fatalf("r2=%+v", r2)
	}
}

func TestFTSSearch(t *testing.T) {
	dir := fixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()
	results, err := st.FTSSearch("Greeter", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 {
		t.Fatal("expected FTS hits for Greeter")
	}
}

func TestPruneDeleted(t *testing.T) {
	dir := fixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "src", "sample.py")); err != nil {
		t.Fatal(err)
	}
	r, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pruned != 1 {
		t.Fatalf("pruned=%d want 1", r.Pruned)
	}
	st := openIndexed(t, dir)
	defer st.Close()
	stats, _ := st.Stats()
	if stats.Files != 0 {
		t.Fatalf("files=%d after prune", stats.Files)
	}
}

func TestCallGraphExplore(t *testing.T) {
	dir := graphFixtureDir(t)
	r, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Indexed != 2 {
		t.Fatalf("indexed=%d want 2", r.Indexed)
	}

	st := openIndexed(t, dir)
	defer st.Close()

	stats, err := st.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Edges == 0 {
		t.Fatal("expected edges > 0")
	}

	ex, err := st.Explore("store_city")
	if err != nil {
		t.Fatal(err)
	}
	if ex == nil {
		t.Fatal("store_city not found")
	}
	if ex.FanIn < 2 {
		t.Fatalf("fan-in=%d want >= 2 callers", ex.FanIn)
	}
	if ex.FanOut < 1 {
		t.Fatalf("fan-out=%d want >= 1 (normalize)", ex.FanOut)
	}
	foundNormalize := false
	for _, c := range ex.Callees {
		if c.SymbolName == "normalize" {
			foundNormalize = true
		}
	}
	if !foundNormalize {
		t.Fatalf("expected callee normalize, got %+v", ex.Callees)
	}
	callerNames := map[string]bool{}
	for _, c := range ex.Callers {
		callerNames[c.SymbolName] = true
	}
	if !callerNames["handle_checkout"] || !callerNames["sync_cities"] {
		t.Fatalf("callers=%v want handle_checkout and sync_cities", callerNames)
	}

	path, err := st.Path("handle_checkout", "normalize")
	if err != nil {
		t.Fatal(err)
	}
	if len(path) == 0 {
		t.Fatal("expected path handle_checkout → normalize")
	}
	last := path[len(path)-1]
	if last.To != "normalize" {
		t.Fatalf("path end=%q want normalize; hops=%+v", last.To, path)
	}

	impact, err := st.Impact("store_city")
	if err != nil {
		t.Fatal(err)
	}
	if impact == nil || len(impact.Callers) < 2 {
		t.Fatalf("impact callers=%+v", impact)
	}
}

func TestGoParserIndexed(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	code := `package pkg

import "fmt"

func Helper() string {
	return "x"
}

func Run() {
	fmt.Println(Helper())
}
`
	if err := os.WriteFile(filepath.Join(src, "main.go"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	dir = initProject(t, dir)
	r, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Indexed != 1 {
		t.Fatalf("result=%+v", r)
	}
	st := openIndexed(t, dir)
	defer st.Close()
	ex, err := st.Explore("Run")
	if err != nil {
		t.Fatal(err)
	}
	if ex == nil {
		t.Fatal("Run not found")
	}
	found := false
	for _, c := range ex.Callees {
		if c.SymbolName == "Helper" || strings.Contains(c.SymbolName, "Println") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected Helper or Println in callees: %+v", ex.Callees)
	}
	helper, err := st.Explore("Helper")
	if err != nil {
		t.Fatal(err)
	}
	if helper == nil || helper.FanIn < 1 {
		t.Fatalf("Helper fan-in=%v", helper)
	}
}

func TestIndexRequiresMarker(t *testing.T) {
	withDataRoot(t)
	dir := t.TempDir()
	_, err := indexer.IndexPath(dir, false)
	if err == nil {
		t.Fatal("expected error without marker")
	}
}

func TestPackageOutline(t *testing.T) {
	dir := graphFixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()

	if _, err := st.PackageOutline(""); err == nil {
		t.Fatal("empty dir must error")
	}
	if _, err := st.PackageOutline("/"); err == nil {
		t.Fatal("slash-only dir must error")
	}

	out, err := st.PackageOutline("src")
	if err != nil {
		t.Fatal(err)
	}
	if out.FileCount != 2 {
		t.Fatalf("files=%d want 2", out.FileCount)
	}
	if len(out.Entries) == 0 {
		t.Fatal("expected symbols under src")
	}
	var storeCity *store.PackageEntry
	for i := range out.Entries {
		if out.Entries[i].Symbol.Name == "store_city" {
			storeCity = &out.Entries[i]
			break
		}
	}
	if storeCity == nil {
		t.Fatal("store_city missing from package outline")
	}
	if storeCity.FanIn < 2 {
		t.Fatalf("store_city fan-in=%d want >= 2", storeCity.FanIn)
	}
}

func TestPackageOutlineEmptyDir(t *testing.T) {
	dir := graphFixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()
	out, err := st.PackageOutline("does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	if out.FileCount != 0 || len(out.Entries) != 0 {
		t.Fatalf("expected empty outline, got %+v", out)
	}
}

func TestModuleLevelCallFanIn(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	code := `normalize("x")

def normalize(s: str) -> str:
    return s.strip()
`
	if err := os.WriteFile(filepath.Join(src, "mod.py"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	dir = initProject(t, dir)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()

	ex, err := st.Explore("normalize")
	if err != nil {
		t.Fatal(err)
	}
	if ex == nil {
		t.Fatal("normalize not found")
	}
	if ex.FanIn < 1 {
		t.Fatalf("fan-in=%d want >= 1 (module-level call)", ex.FanIn)
	}
	foundModule := false
	for _, c := range ex.Callers {
		if c.SymbolName == "" || c.SymbolID == 0 {
			foundModule = true
			break
		}
	}
	if !foundModule {
		t.Fatalf("expected module-level caller (empty from_symbol), got %+v", ex.Callers)
	}
}

func TestGraphFixtureCallStats(t *testing.T) {
	dir := graphFixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()

	stats, err := st.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.CallsResolved <= 0 {
		t.Fatalf("CallsResolved=%d want > 0", stats.CallsResolved)
	}
	if stats.CallsResolved > stats.CallsTotal {
		t.Fatalf("CallsResolved=%d > CallsTotal=%d", stats.CallsResolved, stats.CallsTotal)
	}
	if len(stats.CallsByLanguage) == 0 {
		t.Fatal("CallsByLanguage empty")
	}
	foundPy := false
	for _, lc := range stats.CallsByLanguage {
		if lc.Language == "python" && lc.Total > 0 {
			foundPy = true
			if lc.Resolved > lc.Total {
				t.Fatalf("python resolved=%d > total=%d", lc.Resolved, lc.Total)
			}
		}
	}
	if !foundPy {
		t.Fatalf("want python in CallsByLanguage: %+v", stats.CallsByLanguage)
	}
}

func TestIndex_QualifierResolvesSelfCall(t *testing.T) {
	withDataRoot(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	code := `class A:
    def run(self):
        return 1
    def m(self):
        return self.run()

class B:
    def run(self):
        return 2
`
	if err := os.WriteFile(filepath.Join(src, "ab.py"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	dir = initProject(t, dir)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()

	ex, err := st.Explore("m")
	if err != nil {
		t.Fatal(err)
	}
	if ex == nil {
		t.Fatal("Explore(m) nil")
	}
	if len(ex.Callees) != 1 {
		t.Fatalf("callees=%+v want 1", ex.Callees)
	}
	cal := ex.Callees[0]
	if cal.SymbolName != "run" {
		t.Fatalf("callee name=%q want run", cal.SymbolName)
	}
	if cal.SymbolID == 0 {
		t.Fatal("callee unresolved; want A's run via to_qualifier")
	}
	// confirm target is A's run, not B's
	syms, err := st.LookupSymbol("run")
	if err != nil {
		t.Fatal(err)
	}
	var runAID, runBID int64
	for _, s := range syms {
		switch s.ParentName {
		case "A":
			runAID = s.ID
		case "B":
			runBID = s.ID
		}
	}
	if runAID == 0 || runBID == 0 {
		t.Fatalf("want both A.run and B.run: %+v", syms)
	}
	if cal.SymbolID != runAID {
		t.Fatalf("resolved to %d; want A's run=%d (not B=%d)", cal.SymbolID, runAID, runBID)
	}
}

func TestSymlinkedDirIsNotAnError(t *testing.T) {
	dir := fixtureDir(t)
	target := filepath.Join(dir, "real")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
}

func TestFailedScanPreservesIndexAndRetries(t *testing.T) {
	dir := graphFixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()
	before, err := st.AllFiles()
	if err != nil {
		t.Fatal(err)
	}

	// A valid change, a deletion and a failing parse must not publish partially.
	if err := os.WriteFile(filepath.Join(dir, "src", "caller.py"), []byte("def replacement():\n    pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "src", "helper.py")); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "src", "z_broken.py")
	if err := os.WriteFile(broken, []byte("def broken(\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := indexer.IndexPath(dir, false); err == nil {
		t.Fatal("expected parse error")
	}
	after, err := st.AllFiles()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) {
		t.Fatalf("failed scan changed metadata: before=%v after=%v", before, after)
	}
	hits, err := st.FTSSearch("store_city", 20)
	if err != nil || len(hits) == 0 {
		t.Fatalf("last valid FTS entries lost: %v, %v", hits, err)
	}
	ex, err := st.Explore("store_city")
	if err != nil || ex == nil || ex.FanIn < 2 {
		t.Fatalf("last valid graph lost: %v, %v", ex, err)
	}

	if err := os.WriteFile(broken, []byte("def repaired():\n    pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := indexer.IndexPath(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Indexed != 2 || result.Pruned != 1 {
		t.Fatalf("retry result=%+v", result)
	}
	hits, err = st.FTSSearch("store_city", 20)
	if err != nil || len(hits) != 0 {
		t.Fatalf("stale FTS entries after retry: %v, %v", hits, err)
	}
}

func TestFailedIgnoreReadPreservesIndex(t *testing.T) {
	dir := fixtureDir(t)
	if _, err := indexer.IndexPath(dir, false); err != nil {
		t.Fatal(err)
	}
	st := openIndexed(t, dir)
	defer st.Close()
	before, err := st.AllFiles()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "src", "sample.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".gitignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := indexer.IndexPath(dir, false); err == nil {
		t.Fatal("expected ignore read error")
	}
	after, err := st.AllFiles()
	if err != nil || !slices.Equal(before, after) {
		t.Fatalf("failed scan pruned data: %v, %v", after, err)
	}
}

func TestCanonicalIdentityPreservesHomonymsAndCallSites(t *testing.T) {
	dir:=t.TempDir()
	source:="class A:\n    def run(self):\n        first(); first()\nclass B:\n    def run(self):\n        second()\n"
	if err:=os.WriteFile(filepath.Join(dir,"main.py"),[]byte(source),0o644);err!=nil{t.Fatal(err)}
	dir=initProject(t,dir)
	if _,err:=indexer.IndexPath(dir,false);err!=nil{t.Fatal(err)}
	st:=openIndexed(t,dir)
	defer st.Close()
	rows,err:=st.LookupSymbol("run")
	if err!=nil||len(rows)!=2{t.Fatalf("rows=%+v err=%v",rows,err)}
	if rows[0].CanonicalID==""||rows[0].CanonicalID==rows[1].CanonicalID||rows[0].ParentIdentity==rows[1].ParentIdentity{t.Fatalf("identities=%+v",rows)}
	if _,err:=st.Explore("run");err==nil{t.Fatal("ambiguous declaration accepted")}
	for _, row := range rows {
		ex,err:=st.Explore(row.CanonicalID)
		if err!=nil||ex==nil||ex.Symbol.CanonicalID!=row.CanonicalID{t.Fatalf("identity selection: %+v %v",ex,err)}
		impact,err:=st.Impact(row.CanonicalID)
		if err!=nil||impact==nil||impact.Symbol.CanonicalID!=row.CanonicalID{t.Fatalf("identity impact: %+v %v",impact,err)}
	}
	if row,err:=st.Explore("ru");err!=nil||row!=nil{t.Fatalf("prefix selected graph endpoint: %v %v",row,err)}
	for _,row:=range rows {
		calls,err:=st.CallOccurrences(row.ID,10)
		if err!=nil{t.Fatal(err)}
		want,count:="first",2;if row.ParentName=="B"{want,count="second",1}
		if len(calls)!=count{t.Fatalf("%s calls=%v",row.ParentName,calls)}
		for _,c:=range calls {if c.SymbolName!=want||c.Resolution!="unresolved"{t.Fatalf("call=%+v",c)}}
		if count==2&&calls[0].Column==calls[1].Column{t.Fatal("same-line call sites collapsed")}
	}
	stats,err:=st.Stats()
	if err!=nil||stats.CallsTotal!=3{t.Fatalf("stats=%+v err=%v",stats,err)}
	if _,err:=indexer.IndexPath(dir,true);err!=nil{t.Fatal(err)}
	again,err:=st.LookupSymbol("run")
	if err!=nil||len(again)!=2||again[0].CanonicalID!=rows[0].CanonicalID||again[1].CanonicalID!=rows[1].CanonicalID{t.Fatalf("identity changed: %+v %v",again,err)}
}

func TestUnresolvedReceiversAndCrossLanguageNamesDoNotBecomeEdges(t *testing.T) {
	dir:=t.TempDir()
	if err:=os.WriteFile(filepath.Join(dir,"main.py"),[]byte("def target():\n    pass\ndef caller(obj):\n    obj.target()\n    Foreign()\n"),0o644);err!=nil{t.Fatal(err)}
	if err:=os.WriteFile(filepath.Join(dir,"main.go"),[]byte("package sample\nfunc Foreign() {}\n"),0o644);err!=nil{t.Fatal(err)}
	dir=initProject(t,dir)
	if _,err:=indexer.IndexPath(dir,false);err!=nil{t.Fatal(err)}
	st:=openIndexed(t,dir);defer st.Close()
	for _,name:=range []string{"target","Foreign"}{
		ex,err:=st.Explore(name)
		if err!=nil||ex==nil||ex.FanIn!=0{t.Fatalf("%s explore=%+v err=%v",name,ex,err)}
		hops,err:=st.Path("caller",name)
		if err!=nil||len(hops)!=0{t.Fatalf("%s hops=%v err=%v",name,hops,err)}
	}
	stats,err:=st.Stats()
	if err!=nil||stats.CallsTotal!=2||stats.CallsResolved!=0||len(stats.Hotspots)!=0{t.Fatalf("stats=%+v err=%v",stats,err)}
}

func TestExplicitModuleBindingsAndResolutionStates(t *testing.T) {
	dir:=t.TempDir()
	files:=map[string]string{
		"pkg/a.py":"def work():\n    pass\n",
		"other/a.py":"def work():\n    pass\n",
		"main.py":"from pkg.a import work as selected\nimport other.a as second\ndef entry():\n    selected(); second.work(); work(); external.work()\ndef shadow(selected):\n    selected()\n",
		"duplicate.py":"def repeat():\n    pass\ndef repeat():\n    pass\ndef duplicate():\n    repeat()\n",
	}
	for name,source:=range files {
		full:=filepath.Join(dir,name)
		if err:=os.MkdirAll(filepath.Dir(full),0o755);err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(full,[]byte(source),0o644);err!=nil{t.Fatal(err)}
	}
	dir=initProject(t,dir)
	if _,err:=indexer.IndexPath(dir,false);err!=nil{t.Fatal(err)}
	st:=openIndexed(t,dir);defer st.Close()
	entry,err:=st.Explore("entry")
	if err!=nil||entry==nil{t.Fatalf("entry=%+v err=%v",entry,err)}
	if entry.FanOut!=2||len(entry.Callees)!=4{t.Fatalf("entry=%+v",entry)}
	if entry.Callees[0].SymbolName!="work"||entry.Callees[1].SymbolName!="work"||entry.Callees[0].CanonicalID==entry.Callees[1].CanonicalID{t.Fatalf("canonical call targets=%+v",entry.Callees)}
	rows,err:=st.LookupSymbol("work")
	if err!=nil||len(rows)!=2{t.Fatalf("work=%+v %v",rows,err)}
	for _,row:=range rows {
		impact,err:=st.Impact(row.CanonicalID)
		if err!=nil||impact==nil||len(impact.Callers)!=1||len(impact.Importers)!=1{t.Fatalf("impact=%+v err=%v",impact,err)}
		hops,err:=st.Path("entry",row.CanonicalID)
		if err!=nil||len(hops)!=1{t.Fatalf("hops=%+v err=%v",hops,err)}
	}
	shadow,err:=st.Explore("shadow")
	if err!=nil||shadow==nil||shadow.FanOut!=0||len(shadow.Callees)!=1||shadow.Callees[0].Resolution!="unresolved"{t.Fatalf("shadow=%+v err=%v",shadow,err)}
	dup,err:=st.Explore("duplicate")
	if err!=nil||dup==nil||dup.FanOut!=0||len(dup.Callees)!=1||dup.Callees[0].Resolution!="ambiguous"{t.Fatalf("duplicate=%+v err=%v",dup,err)}
	stats,err:=st.Stats()
	if err!=nil||stats.CallsResolved!=2||stats.CallsAmbiguous!=1||stats.CallsTotal!=6{t.Fatalf("stats=%+v err=%v",stats,err)}
}

func TestGoModuleImportAndReceiverIdentity(t *testing.T) {
	dir:=t.TempDir()
	files:=map[string]string{
		"go.mod":"module example.com/project\n\ngo 1.26\n",
		"pkg/a.go":"package pkg\ntype T struct{}\nfunc (t *T) Run(){ t.Helper() }\nfunc Work(){}\n",
		"pkg/b.go":"package pkg\nfunc (t *T) Helper(){}\n",
		"other/a.go":"package other\nfunc Work(){}\n",
		"main.go":"package main\nimport p \"example.com/project/pkg\"\nfunc Entry(){ p.Work(); Work() }\n",
	}
	for name,source:=range files {
		full:=filepath.Join(dir,name)
		if err:=os.MkdirAll(filepath.Dir(full),0o755);err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(full,[]byte(source),0o644);err!=nil{t.Fatal(err)}
	}
	dir=initProject(t,dir)
	if _,err:=indexer.IndexPath(dir,false);err!=nil{t.Fatal(err)}
	st:=openIndexed(t,dir);defer st.Close()
	entry,err:=st.Explore("Entry")
	if err!=nil||entry==nil||entry.FanOut!=1||len(entry.Callees)!=2{t.Fatalf("entry=%+v err=%v",entry,err)}
	rows,err:=st.LookupSymbol("Work")
	if err!=nil||len(rows)!=2{t.Fatalf("rows=%+v err=%v",rows,err)}
	for _,row:=range rows{
		impact,err:=st.Impact(row.CanonicalID)
		want:=0;if row.Path=="pkg/a.go"{want=1}
		if err!=nil||impact==nil||len(impact.Callers)!=want||len(impact.Importers)!=want{t.Fatalf("%s impact=%+v err=%v",row.Path,impact,err)}
	}
	hops,err:=st.Path("Run","Helper")
	if err!=nil||len(hops)!=1{t.Fatalf("receiver hops=%+v err=%v",hops,err)}
	typeGraph,err:=st.Explore("T")
	if err!=nil||typeGraph==nil||!slices.Contains(typeGraph.Children,"Run")||!slices.Contains(typeGraph.Children,"Helper"){t.Fatalf("receiver containment=%+v err=%v",typeGraph,err)}
}

func TestJavaScriptNamedImportsOnlyResolveExports(t *testing.T) {
	dir:=t.TempDir()
	files:=map[string]string{
		"lib.js":"export function publicFn() {}\nfunction privateFn() {}\n",
		"main.js":"import {publicFn as selected, privateFn as hidden} from './lib.js';\nfunction entry(){selected(); hidden();}\n",
	}
	for name,source:=range files{if err:=os.WriteFile(filepath.Join(dir,name),[]byte(source),0o644);err!=nil{t.Fatal(err)}}
	dir=initProject(t,dir)
	if _,err:=indexer.IndexPath(dir,false);err!=nil{t.Fatal(err)}
	st:=openIndexed(t,dir);defer st.Close()
	entry,err:=st.Explore("entry")
	if err!=nil||entry==nil||entry.FanOut!=1||len(entry.Callees)!=2{t.Fatalf("entry=%+v err=%v",entry,err)}
	hops,err:=st.Path("entry","publicFn")
	if err!=nil||len(hops)!=1{t.Fatalf("public hops=%+v err=%v",hops,err)}
	hops,err=st.Path("entry","privateFn")
	if err!=nil||len(hops)!=0{t.Fatalf("private hops=%+v err=%v",hops,err)}
}
