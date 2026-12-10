// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

type variantKind uint32

const (
	variantNone variantKind = iota
	variantNumber
	variantPosition
	variantTargetPosition
	variantString
)

// String returns the Lua constant name for the variant kind.
func (k variantKind) String() string {
	return [...]string{"VARIANT_NONE", "VARIANT_NUMBER", "VARIANT_POSITION", "VARIANT_TARGETPOSITION", "VARIANT_STRING"}[k]
}

type luaVariant struct {
	kind     variantKind
	number   uint32
	text     string
	pos      position.Position
	stackpos int16
}

func (v luaVariant) combatVariant() world.CombatVariant {
	return world.CombatVariant{Kind: uint8(v.kind), Number: v.number, Pos: v.pos, Text: v.text}
}

func (p *popper) variant() luaVariant {
	value := p.value()
	kind := variantKind(int64(luavm.ToFloat(p.L.GetField(value, "type"))))
	switch kind {
	case variantNumber:
		number := luavm.ToFloat(p.L.GetField(value, "number"))
		// getFieldUnsigned converts to uint64 before narrowing to uint32.
		if number >= 0 && number < 1<<64 {
			return luaVariant{kind: kind, number: uint32(uint64(number))}
		}
		// Retain the original narrowing behavior for values outside uint64.
		return luaVariant{kind: kind, number: uint32(int64(number))}
	case variantString:
		return luaVariant{kind: kind, text: luavm.ToString(p.L.GetField(value, "string"))}
	case variantPosition, variantTargetPosition:
		xyz, stackpos := readPosition(p.L, p.L.GetField(value, "pos"))
		return luaVariant{kind: kind, pos: xyz, stackpos: int16(stackpos)}
	}
	return luaVariant{}
}

func streamVariant(v luaVariant) string {
	var b strings.Builder
	b.WriteString("local var = {\ntype = " + strconv.Itoa(int(v.kind)))
	switch v.kind {
	case variantNumber:
		b.WriteString(",\nnumber = " + strconv.FormatUint(uint64(v.number), 10))
	case variantString:
		b.WriteString(",\nstring = " + addQuoted(v.text))
	case variantPosition, variantTargetPosition:
		b.WriteString(",\npos = {\nx = " + strconv.Itoa(int(v.pos.X)) + ",\ny = " + strconv.Itoa(int(v.pos.Y)) +
			",\nz = " + strconv.Itoa(int(v.pos.Z)) + ",\nstackpos = " + strconv.Itoa(int(v.stackpos)) + "\n}\n")
	}
	b.WriteString("\n}\n")
	return b.String()
}

func pushVariant(L *lua.LState, v luaVariant) int {
	L.Push(variantTable(L, v, cString(v.text)))
	return 1
}

func variantTable(L *lua.LState, v luaVariant, text string) *lua.LTable {
	t := L.CreateTable(0, 2)
	t.RawSetStringNumber("type", lua.LNumber(v.kind))
	switch v.kind {
	case variantNumber:
		t.RawSetStringNumber("number", lua.LNumber(v.number))
	case variantString:
		t.RawSetStringText("string", lua.LString(text))
	case variantPosition, variantTargetPosition:
		t.RawSetString("pos", pushPosition(L, v.pos, int64(v.stackpos)))
	}
	return t
}

func toPositionVariant(kind variantKind) lua.LGFunction {
	return func(L *lua.LState) int {
		pos, stackpos := newPopper(L).position()
		return pushVariant(L, luaVariant{kind: kind, pos: pos, stackpos: int16(stackpos)})
	}
}

func registerVariantAPI(b *Binder) {
	_ = b.Set("", "numberToVariant", func(L *lua.LState) int {
		return pushVariant(L, luaVariant{kind: variantNumber, number: newPopper(L).uid()})
	})
	_ = b.Set("", "stringToVariant", func(L *lua.LState) int {
		return pushVariant(L, luaVariant{kind: variantString, text: newPopper(L).str()})
	})
	_ = b.Set("", "positionToVariant", toPositionVariant(variantPosition))
	_ = b.Set("", "targetPositionToVariant", toPositionVariant(variantTargetPosition))
	_ = b.Set("", "variantToNumber", func(L *lua.LState) int {
		return pushNum(L, float64(newPopper(L).variant().number))
	})
	_ = b.Set("", "variantToString", func(L *lua.LState) int {
		text, _, _ := strings.Cut(newPopper(L).variant().text, "\x00")
		L.Push(lua.LString(text))
		return 1
	})
	_ = b.Set("", "variantToPosition", func(L *lua.LState) int {
		v := newPopper(L).variant()
		L.Push(pushPosition(L, v.pos, int64(v.stackpos)))
		return 1
	})
}
