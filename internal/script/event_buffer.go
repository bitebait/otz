// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
)

type eventBuffer struct {
	bound      *luavm.BoundBuffer
	generation uint64
}

type eventLocals struct {
	L           *lua.LState
	text        strings.Builder
	names       []string
	values      []lua.LValue
	trap        string
	prefixError string
}

func (d *Deps) compileBuffer(source string, argLocals int) *luavm.BufferTemplate {
	if d.onBufferCompile != nil {
		d.onBufferCompile()
	}
	return luavm.CompileBuffer(source, argLocals)
}

func (b *eventLocals) add(name, valueText string, value lua.LValue) {
	b.text.WriteString("local ")
	b.text.WriteString(name)
	b.text.WriteString(" = ")
	b.text.WriteString(valueText)
	b.text.WriteByte('\n')
	b.names = append(b.names, name)
	b.values = append(b.values, value)
}

type bufferInteger interface {
	~int | ~int32 | ~int64 | ~uint8 | ~uint16 | ~uint32
}

func bufferNumber[T bufferInteger](b *eventLocals, name string, value T) {
	b.add(name, strconv.FormatInt(int64(value), 10), lua.LNumber(value))
}

func (b *eventLocals) boolean(name string, value bool) {
	b.add(name, strconv.FormatBool(value), lua.LBool(value))
}

func (b *eventLocals) quoted(name, value string) {
	b.add(name, addQuoted(value), lua.LString(value))
}

func (b *eventLocals) table(name, line string, value lua.LValue) {
	b.text.WriteString(line)
	b.names = append(b.names, name)
	b.values = append(b.values, value)
}

func (b *eventLocals) thingTable(name string, t thing, env *scriptEnv, id uint32) {
	fields := thingTableFields(t, env, id)
	b.table(name, formatThing(name, t, fields), fields.bufferTable(b.L))
}

func (fields luaThingFields) bufferTable(L *lua.LState) *lua.LTable {
	tbl := L.CreateTable(0, 4)
	tbl.RawSetString("uid", lua.LNumber(fields.uid))
	tbl.RawSetString("itemid", lua.LNumber(fields.itemID))
	tbl.RawSetString("type", lua.LNumber(fields.kind))
	tbl.RawSetString("actionid", lua.LNumber(fields.actionID))
	return tbl
}

func (b *eventLocals) position(name string, pos position.Position, stackpos int) {
	tbl := pushPosition(b.L, pos, int64(stackpos)).(*lua.LTable)
	tbl.RawSetString("stackpos", lua.LNumber(uint32(stackpos)))
	b.table(name, streamPosition(name, pos, stackpos), tbl)
}

func (e *Event) runEventBuffer(locals *eventLocals, setup func(*luavm.Env)) bool {
	in := e.iface
	text := locals.text.String()
	if e.buffer == nil || locals.names == nil && text != "" {
		return e.deps.loadLuaBuffer(in, text+e.scriptData, setup, &e.audit)
	}
	cell := e.buffer
	if generation := in.StateGeneration(); cell.bound == nil || cell.generation != generation {
		var stable strings.Builder
		for _, name := range locals.names {
			stable.WriteString("local ")
			stable.WriteString(name)
			stable.WriteString(" = nil\n")
		}
		stable.WriteString(locals.trap)
		stable.WriteString(e.scriptData)
		cell.bound = in.BindBuffer(e.deps.compileBuffer(stable.String(), len(locals.names)))
		cell.generation = generation
	}
	bodyPrefix := len(locals.names) + strings.Count(locals.trap, "\n")
	call := luavm.BufferInvocation{
		LoadingText: text + e.scriptData, Values: locals.values,
		BodyPrefix: bodyPrefix, BodyOffset: strings.Count(text, "\n") - bodyPrefix,
		PrefixError: locals.prefixError,
	}
	return e.deps.profileLuaBuffer(func(setup func(*luavm.Env)) bool {
		return in.RunBuffer(cell.bound, call, setup)
	}, setup, &e.audit)
}
