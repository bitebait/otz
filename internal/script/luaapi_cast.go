// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"sort"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

type castAPI struct {
	*luaAPI
	host CastHost
}

func registerCastAPI(a *luaAPI) {
	host := a.d.Cast
	if host == nil {
		return
	}
	c := castAPI{a, host}
	b := a.d.Binder
	_ = b.Set("", "doPlayerSetCastDescription", c.setText("luaDoPlayerSetCastDescription", host.SetCastDescription))
	_ = b.Set("", "doPlayerSetCastPassword", c.setText("luaDoPlayerSetCastPassword", host.SetCastPassword))
	_ = b.Set("", "doPlayerSetCastState", c.setState)
	_ = b.Set("", "getPlayerCast", c.getCast)
	_ = b.Set("", "doPlayerAddCastMute", c.changeAccess("luaDoPlayerAddCastMute", false, true))
	_ = b.Set("", "doPlayerRemoveCastMute", c.changeAccess("luaDoPlayerRemoveCastMute", false, false))
	_ = b.Set("", "doPlayerAddCastBan", c.changeAccess("luaDoPlayerAddCastBan", true, true))
	_ = b.Set("", "doPlayerRemoveCastBan", c.changeAccess("luaDoPlayerRemoveCastBan", true, false))
	_ = b.Set("", "getCastMutes", c.getAccess("luaGetPlayerCastMutes", false))
	_ = b.Set("", "getCastBans", c.getAccess("luaGetPlayerCastBans", true))
	_ = b.Set("", "getCastViewers", c.getViewers)
}

func (c castAPI) setText(fn string, set func(Player, string)) lua.LGFunction {
	return func(L *lua.LState) int {
		args := newPopper(L)
		text := args.str()
		p := c.popPlayer(L, args, fn)
		if p == nil {
			return pushBool(L, false)
		}
		set(p, text)
		return pushBool(L, true)
	}
}

func (c castAPI) setState(L *lua.LState) int {
	args := newPopper(L)
	active := args.number() != 0
	p := c.popPlayer(L, args, "luaDoPlayerSetCastState")
	if p == nil {
		return pushBool(L, false)
	}
	c.host.SetCasting(p, active)
	return pushBool(L, true)
}

func (c castAPI) getCast(L *lua.LState) int {
	p := c.popPlayer(L, newPopper(L), "luaGetPlayerCast")
	if p == nil {
		return pushBool(L, false)
	}
	details := c.host.CastDetails(p)
	table := L.NewTable()
	table.RawSetString("status", lua.LBool(details.Active))
	table.RawSetString("password", lua.LString(cString(details.Password)))
	table.RawSetString("description", lua.LString(cString(details.Description)))
	L.Push(table)
	return 1
}

func (c castAPI) changeAccess(fn string, ban, enable bool) lua.LGFunction {
	return func(L *lua.LState) int {
		args := newPopper(L)
		name := args.str()
		p := c.popPlayer(L, args, fn)
		if p == nil {
			return pushBool(L, false)
		}
		return pushBool(L, c.host.SetCastAccess(p, name, ban, enable))
	}
}

func (c castAPI) getAccess(fn string, ban bool) lua.LGFunction {
	return func(L *lua.LState) int {
		p := c.popPlayer(L, newPopper(L), fn)
		if p == nil {
			return pushBool(L, false)
		}
		table := L.NewTable()
		for _, entry := range c.host.CastAccess(p, ban) {
			row := L.NewTable()
			row.RawSetString("name", lua.LString(cString(entry.Name)))
			row.RawSetString("ip", lua.LNumber(int32(entry.IP)))
			table.Append(row)
		}
		L.Push(table)
		return 1
	}
}

func (c castAPI) getViewers(L *lua.LState) int {
	p := c.popPlayer(L, newPopper(L), "luaGetPlayerCastViewers")
	if p == nil {
		return pushBool(L, false)
	}
	table := L.NewTable()
	for _, viewer := range c.host.CastViewers(p) {
		row := L.NewTable()
		row.RawSetString("name", lua.LString(cString(viewer.Name)))
		row.RawSetString("ip", lua.LNumber(int32(viewer.IP)))
		table.RawSet(lua.LNumber(int32(viewer.ID)), row)
	}
	L.Push(table)
	return 1
}

func (c castAPI) getSpectators(L *lua.LState) int {
	p := c.popPlayer(L, newPopper(L), "luaGetPlayerSpectators")
	if p == nil {
		return pushBool(L, false)
	}
	details := c.host.CastDetails(p)
	table := L.NewTable()
	table.RawSetString("broadcast", lua.LBool(details.Active))
	table.RawSetString("password", lua.LString(cString(details.Password)))
	// The cast host has no guest-chat flag, so this field stays false.
	table.RawSetString("auth", lua.LFalse)
	table.RawSetString("names", spectatorNames(L, c.host.CastViewers(p)))
	table.RawSetString("mutes", accessNames(L, c.host.CastAccess(p, false)))
	table.RawSetString("bans", accessNames(L, c.host.CastAccess(p, true)))
	table.RawSetString("kick", L.NewTable())
	L.Push(table)
	return 1
}

func spectatorNames(L *lua.LState, viewers []world.CastViewerEntry) *lua.LTable {
	t := L.NewTable()
	for _, v := range viewers {
		t.Append(lua.LString(cString(v.Name)))
	}
	return t
}

func accessNames(L *lua.LState, entries []world.CastAccessEntry) *lua.LTable {
	t := L.NewTable()
	for _, e := range entries {
		t.Append(lua.LString(cString(e.Name)))
	}
	return t
}

func (c castAPI) setSpectators(L *lua.LState) int {
	args := newPopper(L)
	data := args.value()
	p := c.popPlayer(L, args, "luaDoPlayerSetSpectators")
	if p == nil {
		return pushBool(L, false)
	}
	tbl, ok := data.(*lua.LTable)
	if !ok {
		return pushBool(L, false)
	}
	details := c.host.CastDetails(p)
	password := luavm.ToString(tbl.RawGetString("password"))
	broadcast := luavm.ToBoolean(tbl.RawGetString("broadcast"))
	stopping := !broadcast && details.Active
	if !stopping {
		c.syncAccess(p, false, luaNameList(tbl.RawGetString("mutes")))
		c.syncAccess(p, true, luaNameList(tbl.RawGetString("bans")))
		if password != cString(details.Password) && password != "" {
			c.disconnectViewers(p, nil, true)
		} else {
			c.disconnectViewers(p, luaNameList(tbl.RawGetString("kick")), false)
		}
		if password != cString(details.Password) {
			c.host.SetCastPassword(p, password)
		}
	}
	if stopping {
		c.host.SetCasting(p, false)
		c.host.SetCastPassword(p, password)
	} else if broadcast && !details.Active {
		c.host.SetCasting(p, true)
	}
	return pushBool(L, true)
}

func luaNameList(v lua.LValue) []string {
	t, ok := v.(*lua.LTable)
	if !ok {
		return nil
	}
	var names []string
	t.ForEach(func(_, value lua.LValue) {
		switch value.Type() {
		case lua.LTString, lua.LTNumber:
			if name := strings.ToLower(luavm.ToString(value)); name != "" {
				names = append(names, name)
			}
		}
	})
	return names
}

func (c castAPI) syncAccess(p Player, ban bool, want []string) {
	byLower := map[string]string{}
	for _, entry := range c.host.CastAccess(p, ban) {
		byLower[strings.ToLower(cString(entry.Name))] = entry.Name
	}
	wantSet := map[string]struct{}{}
	for _, name := range want {
		wantSet[name] = struct{}{}
	}
	var remove, add []string
	for low, stored := range byLower {
		if _, ok := wantSet[low]; !ok {
			remove = append(remove, stored)
		}
	}
	for name := range wantSet {
		if _, ok := byLower[name]; !ok {
			add = append(add, name)
		}
	}
	sort.Strings(remove)
	sort.Strings(add)
	for _, name := range remove {
		c.host.SetCastAccess(p, name, ban, false)
	}
	for _, name := range add {
		c.host.SetCastAccess(p, name, ban, true)
	}
}

func (c castAPI) disconnectViewers(p Player, only []string, all bool) {
	allow := map[string]struct{}{}
	for _, name := range only {
		allow[name] = struct{}{}
	}
	var names []string
	for _, viewer := range c.host.CastViewers(p) {
		if !all {
			if _, ok := allow[strings.ToLower(cString(viewer.Name))]; !ok {
				continue
			}
		}
		names = append(names, viewer.Name)
	}
	sort.Strings(names)
	for _, name := range names {
		c.host.KickCastViewer(p, name)
	}
}
