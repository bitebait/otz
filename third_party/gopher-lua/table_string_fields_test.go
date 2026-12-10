package lua

import (
	"strconv"
	"testing"
)

func TestTableCreateStringMap(t *testing.T) {
	state := NewState()
	t.Cleanup(state.Close)
	for _, hint := range []int{-1, 0, 8} {
		t.Run(strconv.Itoa(hint), func(t *testing.T) {
			table := state.CreateStringMapTable(hint)
			if table.Metatable != LNil || table.array != nil ||
				table.strdict == nil || len(table.strdict) != 0 || len(table.keys) != 0 || table.k2i != nil {
				t.Fatal("expected an empty table backed by a string map")
			}
			if want := max(0, hint); cap(table.keys) != want {
				t.Fatalf("key capacity = %d, want %d", cap(table.keys), want)
			}
			for i := range 7 {
				table.RawSetString(strconv.Itoa(i), LNumber(i))
			}
			if len(table.strdict) != 7 {
				t.Fatal("expected seven fields in the string map")
			}
			for i := range 7 {
				if got := table.strdict[strconv.Itoa(i)]; got != LNumber(i) {
					t.Fatalf("field %d = %v, want %d", i, got, i)
				}
			}
		})
	}
}
