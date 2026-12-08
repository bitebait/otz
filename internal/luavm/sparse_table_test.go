// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"runtime"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestSparseTable(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)

	if err := L.DoString(`
		local t = {[4096] = "sparse"}
		assert(#t == 0 and table.getn(t) == 0 and table.maxn(t) == 4096)
		assert(rawget(t, 4096) == "sparse")
		assert(next(t) == 4096 and next(t, 4096) == nil)
		assert(ipairs(t)(t, 0) == nil)
	`); err != nil {
		t.Fatal(err)
	}

	const high = 16777343
	tbl := L.CreateTable(0, 0)
	tbl.RawSet(lua.LNumber(high), lua.LString("old"))
	tbl.RawSetInt(high, lua.LString("sparse"))
	tbl.RawSetInt(3, lua.LString("third"))
	tbl.RawSetInt(0, lua.LString("zero"))
	tbl.RawSetString("tag", lua.LTrue)
	if v := tbl.RawGetInt(high); v != lua.LString("sparse") {
		t.Fatalf("RawGetInt returned %v", v)
	}
	want := map[lua.LValue]lua.LValue{
		lua.LNumber(high):  lua.LString("sparse"),
		lua.LNumber(3):     lua.LString("third"),
		lua.LNumber(0):     lua.LString("zero"),
		lua.LString("tag"): lua.LTrue,
	}
	tbl.ForEach(func(k, v lua.LValue) {
		if want[k] != v {
			t.Errorf("ForEach: unexpected entry %v=%v", k, v)
		}
		delete(want, k)
	})
	if len(want) != 0 {
		t.Errorf("ForEach skipped %v", want)
	}

	L.SetGlobal("probe", tbl)
	if err := L.DoString(`
		local t, high = probe, 16777343
		assert(t[high] == "sparse" and rawget(t, high) == "sparse")
		assert(#t == 0 and table.maxn(t) == high)
		assert(ipairs(t)(t, 0) == nil)
		t[1] = "first"
		t[2] = "second"
		assert(#t == 3 and table.getn(t) == 3 and table.maxn(t) == high)
		local dense = {}
		for i, v in ipairs(t) do dense[i] = v end
		assert(table.concat(dense, ",") == "first,second,third")

		table.insert(t, 2, "inserted")
		assert(#t == 4 and t[4] == "third" and t[high] == "sparse")
		assert(table.remove(t, 2) == "inserted" and #t == 3 and t[3] == "third")

		local seen, count = {}, 0
		for k, v in pairs(t) do
			assert(not seen[k] and t[k] == v)
			seen[k] = true
			count = count + 1
			if k == high then rawset(t, high, nil) end
		end
		assert(count == 6 and seen[high] and seen[0] and seen.tag and seen[3])
		assert(t[high] == nil and table.maxn(t) == 3)
		rawset(t, high, "new")
		assert(t[high] == "new" and #t == 3)
	`); err != nil {
		t.Fatal(err)
	}
}

func TestSparseTableAllocation(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)
	probe := L.NewTable()
	probe.RawSetInt(4096, lua.LTrue)
	if probe.Len() != 0 {
		t.Fatalf("a single sparse key produced length %d", probe.Len())
	}
	measure := func(first, count int) uint64 {
		t.Helper()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		table := L.CreateTable(0, count)
		for i := range count {
			table.RawSetInt(first+i, lua.LTrue)
		}
		runtime.ReadMemStats(&after)
		if table.Len() != 0 || table.MaxN() != lua.LNumber(first+count-1) {
			t.Fatalf("sparse table with %d entries: length %d, maxn %v", count, table.Len(), table.MaxN())
		}
		runtime.KeepAlive(table)
		return after.TotalAlloc - before.TotalAlloc
	}
	const count = 128
	low := measure(4096, count)
	high := measure(16777343, count)
	large := measure(16777343, 8*count)
	t.Logf("allocated bytes: %d low keys %d; %d high keys %d; %d high keys %d", count, low, count, high, 8*count, large)
	if high > low+64*1024 || large > 512*1024 {
		t.Fatalf("sparse allocation exceeds the limit: low=%d, high=%d, high×8=%d bytes", low, high, large)
	}
}

func TestSparseTableConcat(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)
	if err := L.DoString(`
		local t = setmetatable({}, {__index = function() error("index metamethod") end})
		t[4] = "x"
		t[5] = 7
		assert(table.concat(t, "", 4, 4) == "x", "sparse key within the explicit range")
		assert(table.concat(t, ":", 4, 5) == "x:7")
		assert(table.concat(t, "", 5, 4) == "")
		local ok, err = pcall(table.concat, t, "", 3, 4)
		assert(not ok and string.find(err, "index 3", 1, true))

		t[0], t[-1] = "zero", "menos um"
		assert(table.concat(t, ":", -1, 0) == "menos um:zero")
		t[2147483647] = "alto"
		assert(table.concat(t, "", 2147483647, 2147483647) == "alto")
		assert(table.concat({"a", "b"}, ":", 2) == "b")
		assert(table.concat({"a", "b"}, ":", 3) == "")
	`); err != nil {
		t.Fatal(err)
	}
}

func TestSparseTableMaxN(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)
	if err := L.DoString(`
		local t = {[-1] = true, [0] = true, ["10"] = true}
		assert(table.maxn(t) == 0)
		t[1] = true
		t[3.5] = true
		assert(table.maxn(t) == 3.5, "largest fractional key")
		t[2147483647] = true
		assert(table.maxn(t) == 2147483647, "chave grande inteira")
		t[2147483647] = nil
		assert(table.maxn(t) == 3.5)
		t[3.5] = nil
		assert(table.maxn(t) == 1)
	`); err != nil {
		t.Fatal(err)
	}
}
