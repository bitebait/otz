// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
)

func registerHouseAPI(a *luaAPI) {
	b := a.d.Binder
	_ = b.Set("", "getHouseByPlayerGUID", a.getHouseByPlayerGUID)
	_ = b.Set("", "setHouseAccessList", a.setHouseAccessList)
	_ = b.Set("", "setHouseOwner", a.setHouseOwner)
	_ = b.Set("", "getTownHouses", a.getTownHouses)
	_ = b.Set("", "doCleanHouse", a.doCleanHouse)
	_ = b.Set("", "doUpdateHouseAuctions", a.doUpdateHouseAuctions)
	_ = b.Set("", "doPlayerSetGuildId", a.doPlayerSetGuildID)
	_ = b.Set("", "doPlayerSetGuildLevel", a.doPlayerSetGuildLevel)
	_ = b.Set("", "doPlayerSetGuildNick", a.doPlayerSetGuildNick)
	_ = b.Set("", "getGuildId", a.getGuildID)
	_ = b.Set("", "getGuildMotd", a.getGuildMotd)
	_ = b.Set("", "doGuildAddEnemy", a.doGuildAddEnemy)
	_ = b.Set("", "doGuildRemoveEnemy", a.doGuildRemoveEnemy)
	_ = b.Set("", "getCreatureGuildEmblem", a.getCreatureGuildEmblem)
	_ = b.Set("", "doCreatureSetGuildEmblem", a.doCreatureSetGuildEmblem)
}

func (a *luaAPI) getHouseByPlayerGUID(L *lua.LState) int {
	id, ok := a.d.Housing.HouseByPlayerGUID(uint32(newPopper(L).number()))
	if !ok {
		L.Push(lua.LNil)
		return 1
	}
	return pushNum(L, float64(id))
}

func (a *luaAPI) setHouseAccessList(L *lua.LState) int {
	p := newPopper(L)
	list := p.str()
	listID := uint32(p.number())
	houseID := uint32(p.number())
	if a.d.Housing.HouseByID(houseID) == nil {
		a.notFound("luaSetHouseAccessList", luaErrHouseNotFound)
		return pushBool(L, false)
	}
	a.d.Housing.SetHouseAccessList(houseID, listID, list)
	return pushBool(L, true)
}

func (a *luaAPI) setHouseOwner(L *lua.LState) int {
	params := L.GetTop()
	clean := true
	p := newPopper(L)
	if params > 2 {
		clean = p.number() != 0
	}
	owner := uint32(p.number())
	houseID := uint32(p.number())
	ok, found := a.d.Housing.SetHouseOwner(houseID, owner, clean)
	if !found {
		a.notFound("luaSetHouseOwner", luaErrHouseNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, ok)
}

func (a *luaAPI) getTownHouses(L *lua.LState) int {
	var townID uint32
	if L.GetTop() > 0 {
		townID = uint32(newPopper(L).number())
	}
	t := L.NewTable()
	for _, h := range a.d.Housing.Houses() {
		if townID != 0 && h.TownID != townID {
			continue
		}
		t.Append(lua.LNumber(h.ID))
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) doCleanHouse(L *lua.LState) int {
	return pushBool(L, a.d.Housing.CleanHouse(uint32(newPopper(L).number())))
}

func (a *luaAPI) doUpdateHouseAuctions(L *lua.LState) int {
	return pushBool(L, a.d.Housing.UpdateHouseAuctions())
}

func (a *luaAPI) doPlayerSetGuildID(L *lua.LState) int {
	p := newPopper(L)
	id := uint32(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerSetGuildId")
	if player == nil {
		return pushBool(L, false)
	}
	return pushBool(L, a.d.Guild.SetPlayerGuildID(player, id))
}

func (a *luaAPI) doPlayerSetGuildLevel(L *lua.LState) int {
	params := L.GetTop()
	var rank uint32
	p := newPopper(L)
	if params > 2 {
		rank = uint32(p.number())
	}
	level := enums.GuildLevel(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerSetGuildLevel")
	if player == nil {
		return pushBool(L, false)
	}
	return pushBool(L, a.d.Guild.SetPlayerGuildLevel(player, level, rank))
}

func (a *luaAPI) doPlayerSetGuildNick(L *lua.LState) int {
	p := newPopper(L)
	nick := p.str()
	player := a.popPlayer(L, p, "luaDoPlayerSetGuildNick")
	if player == nil {
		return pushBool(L, false)
	}
	a.d.Guild.SetPlayerGuildNick(player, nick)
	return pushBool(L, true)
}

func (a *luaAPI) getGuildID(L *lua.LState) int {
	id, ok := a.d.Guild.GuildIDByName(newPopper(L).str())
	if !ok {
		return pushBool(L, false)
	}
	return pushNum(L, float64(id))
}

func (a *luaAPI) getGuildMotd(L *lua.LState) int {
	motd, ok := a.d.Guild.GuildMotd(uint32(newPopper(L).number()))
	if !ok {
		return pushBool(L, false)
	}
	L.Push(lua.LString(cString(motd)))
	return 1
}

func (a *luaAPI) doGuildAddEnemy(L *lua.LState) int {
	p := newPopper(L)
	side := p.number()
	if side != int64(enums.WAR_GUILD) && side != int64(enums.WAR_ENEMY) {
		return pushBool(L, false)
	}
	war := enums.War{Type: enums.WarType(side), War: uint32(p.number())}
	enemy := uint32(p.number())
	guild := uint32(p.number())
	return pushNum(L, float64(a.d.Guild.GuildAddEnemy(guild, enemy, war)))
}

func (a *luaAPI) doGuildRemoveEnemy(L *lua.LState) int {
	p := newPopper(L)
	enemy := uint32(p.number())
	guild := uint32(p.number())
	return pushNum(L, float64(a.d.Guild.GuildRemoveEnemy(guild, enemy)))
}
