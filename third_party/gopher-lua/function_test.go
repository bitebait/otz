package lua

import (
	"strings"
	"testing"
)

func TestCompiledFunctionReleasesSpareCapacity(t *testing.T) {
	state := NewState()
	defer state.Close()
	fn, err := state.Load(strings.NewReader(`
local prefix = "hello"
local function decorate(s)
	if s ~= "" then
		return prefix .. string.upper(s)
	end
	return prefix
end
return decorate(" lua"), decorate("")
`), "compact.lua")
	if err != nil {
		t.Fatal(err)
	}
	checkProtoCapacity(t, fn.Proto)
	if len(fn.Proto.FunctionPrototypes) != 1 {
		t.Fatal("missing nested prototype")
	}
	child := fn.Proto.FunctionPrototypes[0]
	if len(child.DbgUpvalues) != 1 || child.DbgUpvalues[0] != "prefix" || len(child.DbgCalls) == 0 {
		t.Fatal("missing nested debug data")
	}
	state.Push(fn)
	if err := state.PCall(0, 2, nil); err != nil {
		t.Fatal(err)
	}
	if state.Get(-2) != LString("hello LUA") || state.Get(-1) != LString("hello") {
		t.Fatal("compacted bytecode returned unexpected values")
	}
}

func checkProtoCapacity(t *testing.T, proto *FunctionProto) {
	t.Helper()
	for _, field := range []struct {
		name             string
		length, capacity int
	}{
		{"Code", len(proto.Code), cap(proto.Code)},
		{"Constants", len(proto.Constants), cap(proto.Constants)},
		{"FunctionPrototypes", len(proto.FunctionPrototypes), cap(proto.FunctionPrototypes)},
		{"DbgSourcePositions", len(proto.DbgSourcePositions), cap(proto.DbgSourcePositions)},
		{"DbgLocals", len(proto.DbgLocals), cap(proto.DbgLocals)},
		{"DbgCalls", len(proto.DbgCalls), cap(proto.DbgCalls)},
		{"DbgUpvalues", len(proto.DbgUpvalues), cap(proto.DbgUpvalues)},
		{"stringConstants", len(proto.stringConstants), cap(proto.stringConstants)},
	} {
		if field.length != field.capacity {
			t.Errorf("%s: length %d, capacity %d", field.name, field.length, field.capacity)
		}
	}
	if len(proto.Code) != len(proto.DbgSourcePositions) {
		t.Fatal("bytecode and source positions are misaligned")
	}
	for _, child := range proto.FunctionPrototypes {
		checkProtoCapacity(t, child)
	}
}
