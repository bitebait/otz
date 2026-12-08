// SPDX-License-Identifier: GPL-3.0-or-later

//
// Position is comparable and can serve as a map key. Its operators preserve
// the C++ behavior.

package position

import "fmt"

// Direction uses int32 like the C++ enum, preserving out-of-range values
// from the client and Lua.
type Direction int32

const (
	NORTH     Direction = 0
	EAST      Direction = 1
	SOUTH     Direction = 2
	WEST      Direction = 3
	SOUTHWEST Direction = 4
	SOUTHEAST Direction = 5
	NORTHWEST Direction = 6
	NORTHEAST Direction = 7
)

// String ports operator<< for Direction. Out-of-range values produce an
// empty string because the C++ switch has no default.
func (d Direction) String() string {
	switch d {
	case NORTH:
		return "North"
	case EAST:
		return "East"
	case WEST:
		return "West"
	case SOUTH:
		return "South"
	case SOUTHWEST:
		return "South-West"
	case SOUTHEAST:
		return "South-East"
	case NORTHWEST:
		return "North-West"
	case NORTHEAST:
		return "North-East"
	}
	return ""
}

type (
	PositionPair [2]int32
	PairVector   []PositionPair
	DirVector    []Direction
)

// Position ports the C++ class with unsigned 16-bit coordinates.
type Position struct {
	X, Y, Z uint16
}

// New ports Position(_x, _y, _z).
func New(x, y, z uint16) Position { return Position{x, y, z} }

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// AreInRange3 ports areInRange<dx, dy, dz>(p1, p2). As in C++,
// subtraction uses int to avoid 16-bit wraparound.
func AreInRange3(dx, dy, dz uint16, p1, p2 Position) bool {
	return !(abs(int(p1.X)-int(p2.X)) > int(dx) ||
		abs(int(p1.Y)-int(p2.Y)) > int(dy) ||
		abs(int(p1.Z)-int(p2.Z)) > int(dz))
}

// AreInRange2 ports areInRange<dx, dy>(p1, p2), which ignores Z.
func AreInRange2(dx, dy uint16, p1, p2 Position) bool {
	return !(abs(int(p1.X)-int(p2.X)) > int(dx) ||
		abs(int(p1.Y)-int(p2.Y)) > int(dy))
}

// AreInRange uses the coordinates of r as bounds, as in areInRange(r, p1, p2).
func AreInRange(r, p1, p2 Position) bool {
	return AreInRange3(r.X, r.Y, r.Z, p1, p2)
}

// Less orders by Z, then Y, then X, as in operator<.
func (p Position) Less(o Position) bool {
	if p.Z != o.Z {
		return p.Z < o.Z
	}
	if p.Y != o.Y {
		return p.Y < o.Y
	}
	return p.X < o.X
}

// Greater reports whether p follows o in the order defined by Less.
func (p Position) Greater(o Position) bool { return o.Less(p) }

// Add ports operator+ with uint16 wraparound on each coordinate.
func (p Position) Add(o Position) Position {
	return Position{p.X + o.X, p.Y + o.Y, p.Z + o.Z}
}

// Sub ports operator- with uint16 wraparound on each coordinate.
func (p Position) Sub(o Position) Position {
	return Position{p.X - o.X, p.Y - o.Y, p.Z - o.Z}
}

// String ports operator<< for Position: "( 00000 / 00000 / 000 )".
func (p Position) String() string {
	return fmt.Sprintf("( %05d / %05d / %03d )", p.X, p.Y, p.Z)
}

// PositionEx adds the tile stack index used by Lua and use events.
type PositionEx struct {
	Position
	StackPos int16
}

// NewEx ports PositionEx(_x, _y, _z, _stackpos).
func NewEx(x, y, z uint16, stackPos int16) PositionEx {
	return PositionEx{Position{x, y, z}, stackPos}
}

// FromPosition ports PositionEx(Position p, int16_t _stackpos = 0).
func FromPosition(p Position, stackPos int16) PositionEx {
	return PositionEx{p, stackPos}
}

// Equal compares X, Y, Z and the stack index, as in PositionEx::operator==.
func (p PositionEx) Equal(o PositionEx) bool {
	return p.Position == o.Position && p.StackPos == o.StackPos
}

// NotEqual reports whether the coordinates or stack position differ.
func (p PositionEx) NotEqual(o PositionEx) bool { return !p.Equal(o) }
