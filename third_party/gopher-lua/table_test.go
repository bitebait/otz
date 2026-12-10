package lua

import (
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
