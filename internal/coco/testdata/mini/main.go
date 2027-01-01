//go:build wasip1

// mini wasm/v2 guest for host/install tests (not a product coco).
package main

import (
	"encoding/json"
	"unsafe"
	"github.com/jmeiracorbal/hc/contract"
)

var heap = make([]byte, 4*1024*1024)
var heapOff int = 64

//go:wasmexport coco_abi_version
func coco_abi_version() int32 { return contract.Version }

//go:wasmexport coco_alloc
func coco_alloc(size int32) int32 {
	if size <= 0 {
		return 0
	}
	if heapOff+int(size) > len(heap) {
		return 0
	}
	ptr := int32(uintptr(unsafe.Pointer(&heap[heapOff])))
	heapOff += int(size)
	return ptr
}

//go:wasmexport coco_free
func coco_free(ptr, size int32) {
	_ = ptr
	_ = size
}

//go:wasmexport coco_parse
func coco_parse(pathPtr, pathLen, srcPtr, srcLen int32) int64 {
	_ = pathPtr
	_ = pathLen
	_ = srcPtr
	_ = srcLen
	parent := contract.Symbol{Name:"Probe",Kind:"class",Range:contract.Range{LineStart:1,ColumnStart:1,LineEnd:3,ColumnEnd:2}}
	child := contract.Symbol{Name:"run",Kind:"method",ParentID:parent.LocalID(),Range:contract.Range{LineStart:2,ColumnStart:3,LineEnd:2,ColumnEnd:20}}
	res := contract.ParseResult{Version:contract.Version,Module:"probe",Symbols:[]contract.Symbol{parent,child},Refs:[]contract.Ref{
		{Range:child.Range,Kind:contract.RefContains,FromID:parent.LocalID(),TargetKind:contract.TargetDeclaration,TargetID:child.LocalID(),ToName:"run",Expression:"run"},
	}}
	raw, err := json.Marshal(res)
	if err != nil {
		return 0
	}
	outPtr := coco_alloc(int32(len(raw)))
	if outPtr == 0 {
		return 0
	}
	out := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(outPtr))), len(raw))
	copy(out, raw)
	return (int64(outPtr) << 32) | int64(uint32(len(raw)))
}

func main() {}
