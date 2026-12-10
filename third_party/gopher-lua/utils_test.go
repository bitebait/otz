package lua

import "testing"

func TestTableCapacityHint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields int
		want   int
	}{
		{"empty", 0, 0},
		{"below the encoded range", 7, 7},
		{"first encoded size", 8, 8},
		{"last unit step", 15, 15},
		{"first two-field step", 16, 16},
		{"rounds to a two-field step", 17, 18},
		{"last two-field step", 30, 30},
		{"rounds across an exponent boundary", 31, 32},
		{"rounds up to the reservation limit", 1000, 1024},
		{"just above the reservation limit", 1025, 1024},
		{"far above the reservation limit", 8192, 1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if hint := tableCapacityHint(int2Fb(tc.fields)); hint != tc.want {
				t.Errorf("%d fields: got hint %d, want %d", tc.fields, hint, tc.want)
			}
		})
	}
	t.Run("largest bytecode operand", func(t *testing.T) {
		if hint := tableCapacityHint(opMaxArgsB); hint != maxTableCapacityHint {
			t.Fatalf("largest operand: got hint %d, want %d", hint, maxTableCapacityHint)
		}
	})
}
