// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"io"
	"sort"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
)

// ErrUnknownLuaFunction describes a Lua binding that is absent from the registry.
type ErrUnknownLuaFunction struct{ Table, Name string }

// Error formats the missing binding with its table name when available.
func (e ErrUnknownLuaFunction) Error() string {
	if e.Table == "" {
		return "unknown lua function: " + e.Name
	}
	return "unknown lua function: " + e.Table + "." + e.Name
}

// BinderOptions configures the output streams and environment stack for Lua bindings.
type BinderOptions struct {
	Stdout, Clog, Cerr io.Writer
	// Stack remains available for existing callers.
	Stack *luavm.EnvStack
}

type binding struct {
	fn          lua.LGFunction
	implemented bool
}

// Binder tracks the global and table functions available to Lua interfaces.
type Binder struct {
	globals        map[string]*binding
	tables         map[string]map[string]*binding
	extra          map[string]*binding
	order          []string
	tableOrder     []luaTable
	extraOrders    map[string][]string
	registerCompat func(*luavm.Interface)
}

// NewBinder initializes the registry with the known Lua API names.
func NewBinder(o BinderOptions) *Binder {
	b := &Binder{
		globals:     map[string]*binding{},
		tables:      map[string]map[string]*binding{},
		extra:       map[string]*binding{},
		order:       luaGlobalNames,
		tableOrder:  luaTables,
		extraOrders: map[string][]string{"movements": luaMoveEventNames, "npc": luaNpcNames},
	}
	for _, n := range luaGlobalNames {
		b.globals[n] = &binding{fn: b.stub(n)}
	}
	real := map[string]map[string]lua.LGFunction{
		"bit": luavm.BitFuncs(),
		"os":  luavm.OSFuncs(),
		"std": luavm.StdFuncs(o.Stdout, o.Clog, o.Cerr),
	}
	for _, t := range luaTables {
		m := map[string]*binding{}
		for _, n := range t.Names {
			if fn, ok := real[t.Name][n]; ok {
				m[n] = &binding{fn: fn, implemented: true}
			} else {
				m[n] = &binding{fn: b.stub(t.Name + "." + n)}
			}
		}
		b.tables[t.Name] = m
	}
	for _, names := range b.extraOrders {
		for _, n := range names {
			b.extra[n] = &binding{fn: b.stub(n)}
		}
	}
	return b
}

// Missing Lua APIs report a named error during both loading and execution.
func (b *Binder) stub(qualified string) lua.LGFunction { return luavm.NotImplemented(qualified) }

// Set supplies the implementation of a known global or table function.
func (b *Binder) Set(table, name string, fn lua.LGFunction) error {
	var bd *binding
	switch table {
	case "":
		bd = b.globals[name]
	case "movements", "npc":
		for _, n := range b.extraOrders[table] {
			if n == name {
				bd = b.extra[name]
			}
		}
	default:
		bd = b.tables[table][name]
	}
	if bd == nil {
		return ErrUnknownLuaFunction{Table: table, Name: name}
	}
	bd.fn, bd.implemented = fn, true
	return nil
}

// Register follows the original order and reuses existing global tables such as os.
func (b *Binder) Register(in *luavm.Interface) {
	L := in.State()
	for _, n := range b.order {
		L.SetGlobal(n, L.NewFunction(b.globals[n].fn))
	}
	for _, t := range b.tableOrder {
		tbl, ok := L.GetGlobal(t.Name).(*lua.LTable)
		if !ok {
			tbl = L.NewTable()
			L.SetGlobal(t.Name, tbl)
		}
		for _, n := range t.Names {
			L.SetField(tbl, n, L.NewFunction(b.tables[t.Name][n].fn))
		}
	}
	registerDiffAPI(L)
	L.SetGlobal("isInArray", L.NewFunction(luavm.IsInArray))
	if b.registerCompat != nil {
		b.registerCompat(in)
	}
}

// RegisterExtra installs named interface bindings in the given Lua state.
func (b *Binder) RegisterExtra(in *luavm.Interface, interfaces ...string) {
	L := in.State()
	for _, name := range interfaces {
		for _, n := range b.extraOrders[name] {
			L.SetGlobal(n, L.NewFunction(b.extra[n].fn))
		}
	}
}

// BinderStats summarizes implemented bindings and bindings that report a named error.
type BinderStats struct {
	Total, Implemented, Stubs int
	ByTable                   map[string][2]int
}

// Stats counts available and unimplemented bindings by table.
func (b *Binder) Stats() BinderStats {
	s := BinderStats{ByTable: map[string][2]int{}}
	add := func(table string, bd *binding) {
		c := s.ByTable[table]
		if bd.implemented {
			c[0]++
			s.Implemented++
		} else {
			c[1]++
			s.Stubs++
		}
		s.ByTable[table] = c
		s.Total++
	}
	for _, bd := range b.globals {
		add("", bd)
	}
	for t, m := range b.tables {
		for _, bd := range m {
			add(t, bd)
		}
	}
	return s
}

// Pending lists the binding names that still report a named error.
func (b *Binder) Pending() []string {
	var out []string
	for n, bd := range b.globals {
		if !bd.implemented {
			out = append(out, n)
		}
	}
	for t, m := range b.tables {
		for n, bd := range m {
			if !bd.implemented {
				out = append(out, t+"."+n)
			}
		}
	}
	sort.Strings(out)
	return out
}

// String formats the binding counts for display.
func (s BinderStats) String() string {
	return fmt.Sprintf("%d registrations: %d implemented, %d with named errors", s.Total, s.Implemented, s.Stubs)
}
