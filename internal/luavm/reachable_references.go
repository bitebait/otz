// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import lua "github.com/yuin/gopher-lua"

type reachEdge uint8

const (
	reachRoot reachEdge = iota
	reachGlobal
	reachRegistry
	reachEvent
	reachCallback
	reachTableKey
	reachTableValue
	reachMetatable
	reachEnvironment
	reachUpvalue
	reachStackValue
)

type luaReference struct {
	value    lua.LValue
	edge     reachEdge
	key      lua.LValue
	index    int
	callback ReachableFunction
}

func visitLuaReferences(value lua.LValue, add func(luaReference)) {
	switch v := value.(type) {
	case *lua.LTable:
		add(luaReference{value: v.Metatable, edge: reachMetatable})
		v.ForEach(func(k, v lua.LValue) {
			add(luaReference{value: k, edge: reachTableKey})
			add(luaReference{value: v, edge: reachTableValue, key: k})
		})
	case *lua.LFunction:
		if v.Env != nil {
			add(luaReference{value: v.Env, edge: reachEnvironment})
		}
		for i, up := range v.Upvalues {
			if up != nil {
				add(luaReference{value: up.Value(), edge: reachUpvalue, index: i})
			}
		}
	case *lua.LUserData:
		if v.Env != nil {
			add(luaReference{value: v.Env, edge: reachEnvironment})
		}
		add(luaReference{value: v.Metatable, edge: reachMetatable})
	case *lua.LState:
		if v.Env != nil {
			add(luaReference{value: v.Env, edge: reachEnvironment})
		}
		v.VisitStackValues(func(value lua.LValue) {
			add(luaReference{value: value, edge: reachStackValue})
		})
	}
}

func reachableType(value lua.LValue) bool {
	switch value.(type) {
	case *lua.LTable, *lua.LFunction, *lua.LUserData, *lua.LState, lua.LNumber, lua.LString, lua.LBool:
		return true
	}
	return false
}
