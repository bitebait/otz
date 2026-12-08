// SPDX-License-Identifier: GPL-3.0-or-later

// Use Lua 5.1's sort to preserve ordering for equal keys and behavior with non-strict comparators.

package luavm

import (
	lua "github.com/yuin/gopher-lua"
)

func tableSort(L *lua.LState) int {
	tbl := L.CheckTable(1)
	n := tbl.Len()
	var fn *lua.LFunction
	if L.GetTop() >= 2 && L.Get(2) != lua.LNil {
		fn = L.CheckFunction(2)
	}
	s := &auxSorter{L: L, t: tbl, fn: fn}
	s.sort(1, n)
	return 0
}

type auxSorter struct {
	L  *lua.LState
	t  *lua.LTable
	fn *lua.LFunction
}

func (s *auxSorter) get(i int) lua.LValue { return s.t.RawGetInt(i) }

func (s *auxSorter) set(i int, v lua.LValue) { s.L.RawSetInt(s.t, i, v) }

func (s *auxSorter) less(a, b lua.LValue) bool {
	if s.fn == nil {
		return s.lessThan(a, b)
	}
	s.L.Push(s.fn)
	s.L.Push(a)
	s.L.Push(b)
	s.L.Call(2, 1)
	r := s.L.Get(-1)
	s.L.Pop(1)
	return lua.LVAsBool(r)
}

// Lua 5.1 requires the same __lt metamethod on both operands and compares strings by bytes.
func (s *auxSorter) lessThan(a, b lua.LValue) bool {
	ta, tb := a.Type(), b.Type()
	if ta == tb {
		switch x := a.(type) {
		case lua.LNumber:
			return x < b.(lua.LNumber)
		case lua.LString:
			return x < b.(lua.LString)
		}
		if ma := s.L.GetMetaField(a, "__lt"); ma != lua.LNil && ma == s.L.GetMetaField(b, "__lt") {
			return s.L.LessThan(a, b)
		}
	}
	name1, name2 := luaTypeName(a), luaTypeName(b)
	if name1 == name2 {
		s.L.Error(lua.LString("attempt to compare two "+name1+" values"), 0)
	}
	s.L.Error(lua.LString("attempt to compare "+name1+" with "+name2), 0)
	return false
}

func luaTypeName(v lua.LValue) string { return v.Type().String() }

func (s *auxSorter) invalidOrder() {
	s.L.Error(lua.LString("invalid order function for sorting"), 0)
}

// Recurse into the smaller partition and iterate over the larger one to bound stack use.
func (s *auxSorter) sort(l, u int) {
	for l < u {
		al, au := s.get(l), s.get(u)
		if s.less(au, al) {
			s.set(l, au)
			s.set(u, al)
		}
		if u-l == 1 {
			break
		}
		i := (l + u) / 2
		ai, al2 := s.get(i), s.get(l)
		if s.less(ai, al2) {
			s.set(i, al2)
			s.set(l, ai)
		} else {
			au2 := s.get(u)
			if s.less(au2, ai) {
				s.set(i, au2)
				s.set(u, ai)
			}
		}
		if u-l == 2 {
			break
		}
		p := s.get(i)
		um1 := s.get(u - 1)
		s.set(i, um1)
		s.set(u-1, p)
		// The pivot and both endpoints are ordered. Partition only the interior.
		i = l
		j := u - 1
		for {
			i++
			ai = s.get(i)
			for s.less(ai, p) {
				if i > u {
					s.invalidOrder()
				}
				i++
				ai = s.get(i)
			}
			j--
			aj := s.get(j)
			for s.less(p, aj) {
				if j < l {
					s.invalidOrder()
				}
				j--
				aj = s.get(j)
			}
			if j < i {
				break
			}
			s.set(i, aj)
			s.set(j, ai)
		}
		aum1, ai3 := s.get(u-1), s.get(i)
		s.set(u-1, ai3)
		s.set(i, aum1)
		var lo, hi int
		if i-l < u-i {
			lo, hi = l, i-1
			l = i + 1
		} else {
			lo, hi = i+1, u
			u = lo - 2
		}
		s.sort(lo, hi)
	}
}
