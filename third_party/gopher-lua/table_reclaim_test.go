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
	if len(table.keys) > defaultHashCap+5 || table.k2i != nil {
		t.Fatalf("iteration index retained %d slots for two live hash keys", len(table.keys))
	}
	if _, ok := table.deletedHashKeys[LNumber(2)]; ok {
		t.Fatal("deleted key set retained key migrated to the array after compaction")
	}
	var key LValue = LNil
	for _, want := range []LValue{LNumber(1), LNumber(2), LString("keep"), LTrue, LNil} {
		key, _ = table.Next(key)
		if key != want {
			t.Fatalf("next key is %v, want %v", key, want)
		}
	}
	if len(table.k2i) != len(table.keys) || table.deletedHashKeys != nil {
		t.Fatal("hash resume did not replace the deleted key set with an index")
	}
	if _, ok := table.k2i[LNumber(2)]; ok {
		t.Fatal("iteration index retained key migrated to the array")
	}
}

func TestTableIndexesHashOnlyOnResume(t *testing.T) {
	table := newLTable(0, 0)
	table.RawSetString("missing", LNil)
	table.RawSetH(LTrue, LNil)
	if table.k2i != nil || table.deletedHashKeys != nil || len(table.keys) != 0 {
		t.Fatal("deleting absent keys created hash iteration state")
	}

	table.RawSetInt(2, LFalse)
	table.RawSetString("1", LTrue)
	table.RawSetH(LTrue, LNumber(1))
	table.RawSetInt(1, LTrue)
	table.RawSetString("1", LNil)
	table.RawSetString("1", LFalse)
	table.RawSetH(LTrue, LNumber(2))
	if table.RawGetString("1") != LFalse || len(table.keys) != 3 {
		t.Fatal("updating or reinserting changed the historical key count")
	}
	key, _ := table.Next(LNil)
	key, _ = table.Next(key)
	key, _ = table.Next(key)
	if key != LString("1") || table.k2i != nil {
		t.Fatal("traversing the array and starting hash iteration built an index")
	}
	table.RawSetString("1", LNil)
	next, value := table.Next(key)
	if next != LTrue || value != LNumber(2) || table.k2i == nil || table.deletedHashKeys != nil {
		t.Fatal("resuming from a deleted hash key did not use its historical slot")
	}
	next, _ = table.Next(LString("never inserted"))
	if next != LTrue {
		t.Fatalf("unknown cursor returned %v, want true", next)
	}
	table.RawSetH(LTrue, LNil)
	table.RawSetH(LTrue, LNumber(3))
	next, value = table.Next(key)
	if next != LTrue || value != LNumber(3) || len(table.keys) != 3 {
		t.Fatal("indexed reinsertion did not reuse its historical slot")
	}

	empty := newLTable(0, 0)
	empty.RawSetH(LTrue, LTrue)
	empty.RawSetH(LTrue, LNil)
	next, value = empty.Next(LTrue)
	if next != LNil || value != LNil || empty.k2i != nil {
		t.Fatal("resuming with an empty hash built an index")
	}
}

func TestTableCompactsAtSameBoundaryWithAndWithoutIndex(t *testing.T) {
	for _, tc := range []struct {
		name    string
		indexed bool
	}{
		{"without a cursor index", false},
		{"with a cursor index", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := newLTable(0, 0)
			table.RawSetString("first", LTrue)
			table.RawSetString("last", LFalse)
			if tc.indexed {
				table.Next(LString("first"))
			}
			doomed := LNumber(-1)
			for i := 1; i <= 2+defaultHashCap+1; i++ {
				key := LNumber(-i)
				table.RawSetH(key, LTrue)
				table.RawSetH(key, LNil)
			}
			if len(table.keys) != defaultHashCap+5 {
				t.Fatal("compacted before crossing the dead slot limit")
			}
			table.RawSetH(doomed, LTrue)
			if len(table.keys) != defaultHashCap+5 {
				t.Fatal("reinsertion reused neither the old slot nor its capacity")
			}
			table.RawSetH(doomed, LNil)
			table.RawSetH(LTrue, LFalse)
			if len(table.keys) != 3 {
				t.Fatalf("compaction kept %d slots, want 3", len(table.keys))
			}
			if (table.k2i != nil) != tc.indexed || table.deletedHashKeys != nil {
				t.Fatal("compaction changed the index strategy or kept deleted keys")
			}
			table.RawSetH(doomed, LTrue)
			key, _ := table.Next(doomed)
			if key != LNil {
				t.Fatalf("reinserting a reclaimed key did not append it, next = %v", key)
			}
			key, _ = table.Next(LNumber(-2))
			if key != LString("last") {
				t.Fatalf("resuming from a reclaimed cursor returned %v, want last", key)
			}
		})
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
