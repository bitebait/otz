// SPDX-License-Identifier: GPL-3.0-or-later

package position

import "testing"

func TestString(t *testing.T) {
	if got, want := New(95, 117, 7).String(), "( 00095 / 00117 / 007 )"; got != want {
		t.Errorf("String = %q, want %q", got, want)
	}
	if got, want := New(65535, 1, 15).String(), "( 65535 / 00001 / 015 )"; got != want {
		t.Errorf("String = %q, want %q", got, want)
	}
}

func TestDirectionString(t *testing.T) {
	want := []string{"North", "East", "South", "West", "South-West", "South-East", "North-West", "North-East"}
	for i, w := range want {
		if got := Direction(i).String(); got != w {
			t.Errorf("Direction(%d) = %q, want %q", i, got, w)
		}
	}
	if Direction(8).String() != "" || Direction(-1).String() != "" {
		t.Error("Out-of-range enum value should print an empty string")
	}
	if int32(NORTHEAST) != 7 || int32(SOUTHWEST) != 4 {
		t.Error("Unexpected enum numeric values")
	}
}

func TestLessOrder(t *testing.T) {
	// Z takes precedence, followed by Y, then X.
	a := New(100, 100, 7)
	cases := []struct {
		b    Position
		less bool
	}{
		{New(99, 100, 7), false},
		{New(101, 100, 7), true},
		{New(0, 101, 7), true},
		{New(65535, 99, 7), false},
		{New(0, 0, 8), true},
		{New(65535, 65535, 6), false},
		{a, false},
	}
	for _, c := range cases {
		if got := a.Less(c.b); got != c.less {
			t.Errorf("%v < %v = %v, want %v", a, c.b, got, c.less)
		}
		if got, want := a.Greater(c.b), c.b.Less(a); got != want {
			t.Errorf("%v > %v = %v, want %v", a, c.b, got, want)
		}
	}
}

func TestAddSubWrap(t *testing.T) {
	if got := New(65535, 1, 7).Add(New(2, 0, 1)); got != New(1, 1, 8) {
		t.Errorf("Add with wraparound: %v", got)
	}
	if got := New(0, 5, 7).Sub(New(1, 2, 7)); got != New(65535, 3, 0) {
		t.Errorf("Sub with wraparound: %v", got)
	}
}

func TestAreInRange(t *testing.T) {
	a, b := New(100, 100, 7), New(109, 95, 8)
	if !AreInRange3(9, 5, 1, a, b) {
		t.Error("Position exactly at the limit should be in range")
	}
	if AreInRange3(8, 5, 1, a, b) || AreInRange3(9, 4, 1, a, b) || AreInRange3(9, 5, 0, a, b) {
		t.Error("Position one past the limit should be out of range")
	}
	if !AreInRange2(9, 5, a, New(109, 95, 15)) {
		t.Error("The two-axis version should ignore z")
	}
	if !AreInRange(New(9, 5, 1), a, b) || AreInRange(New(8, 5, 1), a, b) {
		t.Error("Range check failed at the position limits")
	}
	// int subtraction gives a distance of 65535 between 0 and 65535.
	if AreInRange2(1, 1, New(0, 0, 7), New(65535, 0, 7)) {
		t.Error("Difference must not wrap at 16 bits")
	}
}

func TestPositionEx(t *testing.T) {
	a := NewEx(1, 2, 3, 4)
	if !a.Equal(FromPosition(New(1, 2, 3), 4)) || a.Equal(NewEx(1, 2, 3, 5)) {
		t.Error("Equal")
	}
	if a.NotEqual(a) {
		t.Error("NotEqual for equal positions should be false")
	}
	if !a.NotEqual(NewEx(1, 2, 3, 9)) {
		t.Error("NotEqual when only stackpos differs should be true")
	}
	if !a.NotEqual(NewEx(9, 2, 3, 9)) {
		t.Error("NotEqual when x differs should be true")
	}
	var zero PositionEx
	if zero.Position != (Position{}) || zero.StackPos != 0 {
		t.Error("zero value")
	}
	m := map[Position]int{New(1, 2, 3): 7}
	if m[a.Position] != 7 {
		t.Error("Position should work as a map key")
	}
}
