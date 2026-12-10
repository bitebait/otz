package lua

import (
	"fmt"
	"strconv"
	"testing"
)

func TestTableNilAssignmentKeepsSequenceLength(t *testing.T) {
	const list = `{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17}`
	for _, tc := range []struct {
		name      string
		setup     string
		arraySize int
		removed   LValue
		length    LNumber
	}{
		{"next slot in a rounded reservation", `sequence = ` + list + `; sequence[18] = nil`, 17, LNumber(17), 16},
		{"raw assignment in a rounded reservation", `sequence = ` + list + `; rawset(sequence, 18, nil)`, 17, LNumber(17), 16},
		{"next slot with a live sparse key", `sequence = ` + list + `; sequence[19] = true; sequence[18] = nil; assert(sequence[19])`, 17, LNumber(17), 16},
		{"next slot in an empty table", `sequence = {}; sequence[1] = nil`, 0, LNil, 0},
		{"next slot after removal", `sequence = {1, 2, 3}; table.remove(sequence); sequence[3] = nil`, 2, LNumber(2), 1},
		{"deleted last element", `sequence = {1, 2, 3}; sequence[3] = nil`, 3, LNumber(2), 1},
		{"nil list field before a value", `sequence = {1, nil, 3}; assert(sequence[3] == 3)`, 3, LNumber(3), 1},
		{"nil list field at the end", `sequence = {1, 2, nil}`, 3, LNumber(2), 1},
		{"list with only nil fields", `sequence = {nil, nil}`, 2, LNil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := NewState()
			defer state.Close()
			if err := state.DoString(tc.setup); err != nil {
				t.Fatal(err)
			}
			sequence := state.GetGlobal("sequence").(*LTable)
			if got := len(sequence.array); got != tc.arraySize {
				t.Errorf("array size = %d, want %d", got, tc.arraySize)
			}
			if err := state.DoString(`removed = table.remove(sequence); length = #sequence`); err != nil {
				t.Fatal(err)
			}
			if got := state.GetGlobal("removed"); got != tc.removed {
				t.Errorf("table.remove = %v, want %v", got, tc.removed)
			}
			if got := state.GetGlobal("length"); got != tc.length {
				t.Errorf("length after removal = %v, want %v", got, tc.length)
			}
		})
	}
}

func BenchmarkTableHash(b *testing.B) {
	keys := []string{"x", "y", "z", "stackpos"}
	for _, hint := range []int{0, 4, 8, 32} {
		b.Run(fmt.Sprintf("construct/%d", hint), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				table := newLTable(0, hint)
				for _, key := range keys {
					table.RawSetString(key, LTrue)
				}
			}
		})
	}
	b.Run("array", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			table := newLTable(4, 0)
			for key := 1; key <= 4; key++ {
				table.RawSetInt(key, LTrue)
			}
		}
	})
	b.Run("overwrite", func(b *testing.B) {
		table := newLTable(0, 4)
		for _, key := range keys {
			table.RawSetString(key, LTrue)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			table.RawSetString(keys[i%len(keys)], LFalse)
		}
	})
	b.Run("coldNext", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			table := newLTable(0, 4)
			for _, key := range keys {
				table.RawSetString(key, LTrue)
			}
			key, _ := table.Next(LNil)
			table.Next(key)
		}
	})
	b.Run("warmNext", func(b *testing.B) {
		table := newLTable(0, 4)
		for _, key := range keys {
			table.RawSetString(key, LTrue)
		}
		key, _ := table.Next(LNil)
		table.Next(key)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			table.Next(key)
		}
	})
	for _, indexed := range []bool{false, true} {
		b.Run(fmt.Sprintf("churn/indexed=%t", indexed), func(b *testing.B) {
			table := newLTable(0, 4)
			table.RawSetString("keep", LTrue)
			if indexed {
				table.Next(LString("keep"))
			}
			churn := make([]string, 2*defaultHashCap)
			for i := range churn {
				churn[i] = strconv.Itoa(i)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				key := churn[i%len(churn)]
				table.RawSetString(key, LTrue)
				table.RawSetString(key, LNil)
			}
		})
	}
}
