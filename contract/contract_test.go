package contract

import "testing"

func TestCanonicalIdentityAndValidation(t *testing.T) {
	a := Symbol{Name:"run",Kind:"function",Range:Range{1,1,1,6}}
	b := Symbol{Name:"run",Kind:"function",Range:Range{2,1,2,6}}
	r := ParseResult{Version:Version,Module:"pkg",Symbols:[]Symbol{a,b},Refs:[]Ref{
		{Range:Range{2,2,2,5},Kind:RefCalls,FromID:b.LocalID(),TargetKind:TargetUnknown,ToName:"f",Expression:"f"},
	}}
	if err:=ValidateSource(r,[]byte("aaaaa\nbbbbb"));err!=nil { t.Fatal(err) }
	x:=Identity("p","go","pkg","a.go",a.LocalID())
	for _, y:=range []string{Identity("q","go","pkg","a.go",a.LocalID()),Identity("p","python","pkg","a.go",a.LocalID()),Identity("p","go","other","a.go",a.LocalID()),Identity("p","go","pkg","b.go",a.LocalID()),Identity("p","go","pkg","a.go",b.LocalID())} {
		if x==y { t.Fatal("identity collision") }
	}
	r.Refs[0].FromID="run"
	if ValidateParseResult(r)==nil { t.Fatal("ambiguous source accepted") }
	r.Refs=nil
	r.Symbols=append(r.Symbols,a)
	if ValidateParseResult(r)==nil { t.Fatal("duplicate declaration accepted") }
}

func TestRejectMalformedRangesAndVersion(t *testing.T) {
	r:=ParseResult{Version:Version,Module:"m",Symbols:[]Symbol{{Name:"x",Kind:"function",Range:Range{1,1,2,1}}}}
	if ValidateSource(r,[]byte("x"))==nil { t.Fatal("out-of-source range accepted") }
	r.Version=1
	if ValidateParseResult(r)==nil { t.Fatal("old protocol accepted") }
}
