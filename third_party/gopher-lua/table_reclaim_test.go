package lua

import (
	"strconv"
	"testing"
)

func TestTableReclaimsDeletedHashSlots(t *testing.T) {
	table := newLTable(0, 0)
	table.RawSetInt(2, LTrue)
	table.RawSetInt(1, LTrue)
	table.RawSetString("keep", LTrue)
	table.RawSetH(LTrue, LTrue)
	for i := range 4 * defaultHashCap {
		name := strconv.Itoa(i)
		table.RawSetString(name, LTrue)
		table.RawSetString(name, LNil)
		key := LNumber(-i - 1)
		table.RawSetH(key, LTrue)
		table.RawSetH(key, LNil)
	}
	if len(table.keys) > defaultHashCap+5 || len(table.k2i) != len(table.keys) {
		t.Fatalf("iteration index retained %d slots for two live hash keys", len(table.keys))
	}
	if _, ok := table.k2i[LNumber(2)]; ok {
		t.Fatal("iteration index retained key migrated to the array")
	}
	var key LValue = LNil
	for _, want := range []LValue{LNumber(1), LNumber(2), LString("keep"), LTrue, LNil} {
		key, _ = table.Next(key)
		if key != want {
			t.Fatalf("next key is %v, want %v", key, want)
		}
	}
}

func TestTablePairsContinuesAfterDeletingCurrentKey(t *testing.T) {
	state := NewState()
	defer state.Close()
	if err := state.DoString(`
		local t, seen = {}, 0
		for i = 1, 80 do t[-i] = true end
		for k in pairs(t) do
			t[k] = nil
			seen = seen + 1
		end
		assert(seen == 80 and next(t) == nil)
	`); err != nil {
		t.Fatal(err)
	}
}
