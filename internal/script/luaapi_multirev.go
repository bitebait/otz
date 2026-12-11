// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
)

// MultiRevChannel supplies the channel metadata returned by the compatibility API.
type MultiRevChannel struct {
	ID            uint16
	Name          string
	Flags         uint16
	Level, Access uint32
}

func (a *luaAPI) registerMultiRev(in *luavm.Interface) {
	L := in.State()
	if a.d.Cast != nil {
		c := castAPI{a, a.d.Cast}
		L.SetGlobal("getPlayerSpectators", L.NewFunction(c.getSpectators))
		L.SetGlobal("doPlayerSetSpectators", L.NewFunction(c.setSpectators))
	}
	if a.d.autoLootEnabled() {
		a.registerAutoLoot(L)
	}
	L.SetFuncs(L.G.Global, map[string]lua.LGFunction{
		"doPlayerOpenChannel":      a.openChannel,
		"doSteerCreature":          a.steerCreature,
		"getChannelList":           a.channelList,
		"getContainerItems":        a.containerItems,
		"getGroupList":             a.groupList,
		"getVocationList":          a.vocationList,
		"doPlayerChangeName":       a.changePlayerName,
		"getCreatureStorageList":   a.creatureStorageList,
		"getStorageList":           a.storageList,
		"doCreatureCastSpell":      a.creatureCastSpell,
		"doCreatureChannelSay":     a.creatureChannelSay,
		"getPlayerClientVersion":   a.clientVersion,
		"getPlayerOperatingSystem": a.operatingSystem,
		"isItemDoor":               a.isItemDoor,
		"existMonsterByName":       a.existMonsterByName,
	})
	L.SetFuncs(L.GetGlobal("std").(*lua.LTable), map[string]lua.LGFunction{
		"vahash":    luavm.VAHash(a.encryptionKey),
		"checkName": luavm.CheckName,
	})
	L.SetFuncs(L.GetGlobal("db").(*lua.LTable), map[string]lua.LGFunction{
		"connected":     a.dbConnected,
		"tableExists":   a.dbTableExists,
		"transBegin":    a.dbTransBegin,
		"transCommit":   a.dbTransactionEnd("db.transCommit", multiRevTransactions.TransCommit),
		"transRollback": a.dbTransactionEnd("db.transRollback", multiRevTransactions.TransRollback),
	})
	if L.GetGlobal("doSetItemActionId") == lua.LNil {
		L.SetGlobal("doSetItemActionId", L.NewFunction(a.setItemActionID))
	}
	for _, alias := range [][2]string{
		{"doItemSetActionId", "doSetItemActionId"},
		{"doSendPlayerExtendedOpcode", "doPlayerSendExtendedOpcode"},
		{"getHouseFromPosition", "getHouseFromPos"},
		{"getThingFromPosition", "getThingFromPos"},
		{"hasCreatureCondition", "getCreatureCondition"},
	} {
		if L.GetGlobal(alias[0]) == lua.LNil {
			L.SetGlobal(alias[0], L.GetGlobal(alias[1]))
		}
	}
	for name, value := range map[string]lua.LNumber{
		"CONST_PROP_MOVABLE":                    6,
		"CONST_PROP_BLOCKINGANDNOTMOVABLE":      7,
		"STACKPOS_TOP_MOVABLE_ITEM_OR_CREATURE": 255,
		"RETURNVALUE_NOTMOVABLE":                10,
		"SKILL_FIRST":                           0,
		"SKILL_LAST":                            6,
		"SKILL__LAST":                           8,
		"GUILD_MEMBER":                          1,
		"GUILD_VICE":                            2,
		"GUILD_LEADER":                          3,
		"DATABASE_NONE":                         0,
		"DATABASE_MYSQL":                        1,
		"DATABASE_SQLITE":                       2,
		"DATABASE_POSTGRESQL":                   3,
		"DATABASE_ODBC":                         4,
	} {
		if L.GetGlobal(name) == lua.LNil {
			L.SetGlobal(name, value)
		}
	}
}

func (a *luaAPI) encryptionKey() string {
	if cfg := a.d.cfg(); cfg != nil {
		if key, ok := cfg.Raw("encryptionKey").(string); ok {
			return key
		}
		return cfg.String(config.EncryptionKey)
	}
	return ""
}

func (a *luaAPI) openChannel(L *lua.LState) int {
	p := newPopper(L)
	channelID := uint16(p.uid())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerOpenChannel", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	call := a.d.OpenChannel
	if call == nil {
		return luavm.NotImplemented("doPlayerOpenChannel")(L)
	}
	return pushBool(L, call(player.ID(), channelID))
}

func (a *luaAPI) steerCreature(L *lua.LState) int {
	p := newPopper(L)
	dest, _ := p.position()
	creature := a.env(L).getCreatureByUID(p.uid())
	if creature == nil {
		a.notFound("luaDoSteerCreature", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	call := a.d.SteerCreature
	if call == nil {
		return luavm.NotImplemented("doSteerCreature")(L)
	}
	return pushBool(L, call(creature.ID(), dest, 0))
}

func (a *luaAPI) channelList(L *lua.LState) int {
	call := a.d.ChannelList
	if call == nil {
		return luavm.NotImplemented("getChannelList")(L)
	}
	channels := call()
	t := L.CreateTable(len(channels), 0)
	for _, channel := range channels {
		entry := L.CreateTable(0, 5)
		entry.RawSetString("id", lua.LNumber(channel.ID))
		entry.RawSetString("name", lua.LString(channel.Name))
		entry.RawSetString("flags", lua.LNumber(channel.Flags))
		entry.RawSetString("level", lua.LNumber(channel.Level))
		entry.RawSetString("access", lua.LNumber(channel.Access))
		t.Append(entry)
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) containerItems(L *lua.LState) int {
	env := a.env(L)
	container := env.getContainerByUID(newPopper(L).uid())
	if container == nil {
		a.notFound("luaGetContainerItems", luaErrContainerNotFound)
		return pushBool(L, false)
	}
	items := container.Contents()
	t := L.CreateTable(len(items), 0)
	for _, item := range items {
		t.Append(pushThing(L, itemOrNil(item), env, 0))
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) groupList(L *lua.LState) int {
	call := a.d.GroupIDs
	if call == nil {
		return luavm.NotImplemented("getGroupList")(L)
	}
	ids := call()
	t := L.CreateTable(len(ids), 0)
	for _, id := range ids {
		if group := a.d.PlayerDirectory.Group(id); group != nil {
			appendNamedID(L, t, id, group.Name)
		}
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) vocationList(L *lua.LState) int {
	var catalog interface{ IDs() []uint32 }
	if a.d.CurrentVocations != nil {
		if current := a.d.CurrentVocations(); current != nil {
			catalog = current
		}
	}
	if catalog == nil {
		catalog, _ = a.d.Vocations.(interface{ IDs() []uint32 })
	}
	if catalog == nil || a.d.PlayerDirectory == nil {
		return luavm.NotImplemented("getVocationList")(L)
	}
	ids := catalog.IDs()
	t := L.CreateTable(len(ids), 0)
	for _, id := range ids {
		if vocation := a.d.PlayerDirectory.Vocation(id); vocation != nil {
			appendNamedID(L, t, id, vocation.Name)
		}
	}
	L.Push(t)
	return 1
}

func appendNamedID(L *lua.LState, list *lua.LTable, id uint32, name string) {
	entry := L.CreateTable(0, 2)
	entry.RawSetString("id", lua.LNumber(id))
	entry.RawSetString("name", lua.LString(name))
	list.Append(entry)
}

func (a *luaAPI) changePlayerName(L *lua.LState) int {
	call := a.d.ChangePlayerName
	if call == nil {
		return luavm.NotImplemented("doPlayerChangeName")(L)
	}
	p := newPopper(L)
	newName, oldName := p.str(), p.str()
	return pushBool(L, call(p.uid(), oldName, newName))
}

func (a *luaAPI) creatureStorageList(L *lua.LState) int {
	creature := a.env(L).getCreatureByUID(newPopper(L).uid())
	if creature == nil {
		a.notFound("luaGetCreatureStorageList", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	call := a.d.CreatureStorageList
	if call == nil {
		return luavm.NotImplemented("getCreatureStorageList")(L)
	}
	entries := call(creature.ID())
	t := L.CreateTable(len(entries), 0)
	for _, entry := range entries {
		t.Append(lua.LString(entry.Key))
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) storageList(L *lua.LState) int {
	storage := a.d.runtime().storage
	keys := make([]persist.StorageKey, 0, len(storage))
	for key := range storage {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, persist.StorageKey.Compare)
	t := L.CreateTable(len(keys), 0)
	for _, key := range keys {
		t.Append(lua.LString(key))
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) isItemDoor(L *lua.LState) int {
	id := newPopper(L).number()
	if a.d.Items == nil || id <= 0 || id >= int64(a.d.Items.Size()) {
		return pushBool(L, false)
	}
	t := a.d.Items.Element(uint32(id))
	return pushBool(L, t != nil && t.IsDoor())
}

func (a *luaAPI) existMonsterByName(L *lua.LState) int {
	if a.d.Monster == nil {
		return luavm.NotImplemented("existMonsterByName")(L)
	}
	_, found := a.d.Monster.MonsterType(newPopper(L).str())
	return pushBool(L, found)
}

func (a *luaAPI) setItemActionID(L *lua.LState) int {
	p := newPopper(L)
	id := int32(p.number())
	item := a.env(L).getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaDoSetItemActionId", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if !item.PrepareMutation() {
		return pushBool(L, false)
	}
	a.setActionID(item, id)
	return pushBool(L, true)
}

func (a *luaAPI) creatureCastSpell(L *lua.LState) int {
	p := newPopper(L)
	name := p.str()
	creature := a.env(L).getCreatureByUID(p.uid())
	if creature == nil {
		a.notFound("luaDoCreatureCastSpell", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	if a.m.Spells != nil {
		if spell := a.m.Spells.GetInstantSpellByName(name); spell != nil && spell.castCreature(a.m, creature) {
			return pushBool(L, true)
		}
	}
	a.notFound("luaDoCreatureCastSpell", luaErrSpellNotFound)
	return pushBool(L, false)
}

func (a *luaAPI) creatureChannelSay(L *lua.LState) int {
	p := newPopper(L)
	channel := uint16(p.uid())
	speakType := uint8(p.uid())
	message := p.str()
	env := a.env(L)
	speakerUID, targetUID := p.uid(), p.uid()
	target := env.getPlayerByUID(targetUID)
	if target == nil {
		a.notFound("luaDoCreatureChannelSay", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	speaker := env.getCreatureByUID(speakerUID)
	if speaker == nil {
		a.notFound("luaDoCreatureChannelSay", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	call := a.d.CreatureChannelSay
	if call == nil {
		return luavm.NotImplemented("doCreatureChannelSay")(L)
	}
	return pushBool(L, call(target.ID(), speaker.ID(), message, speakType, channel))
}

func (a *luaAPI) clientVersion(L *lua.LState) int {
	player := a.env(L).getPlayerByUID(newPopper(L).uid())
	if player == nil {
		a.notFound("luaGetPlayerClientVersion", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	call := a.d.PlayerClientVersion
	if call == nil {
		return luavm.NotImplemented("getPlayerClientVersion")(L)
	}
	return pushNum(L, float64(call(player.ID())))
}

func (a *luaAPI) operatingSystem(L *lua.LState) int {
	player := a.env(L).getPlayerByUID(newPopper(L).uid())
	if player == nil {
		a.notFound("luaGetPlayerOperatingSystem", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	call := a.d.PlayerOperatingSystem
	if call == nil {
		return luavm.NotImplemented("getPlayerOperatingSystem")(L)
	}
	return pushNum(L, float64(call(player.ID())))
}

func (a *luaAPI) dbConnected(L *lua.LState) int {
	db, ok := a.d.DB.(interface{ Connected() bool })
	return pushBool(L, ok && db.Connected())
}

func (a *luaAPI) dbTableExists(L *lua.LState) int {
	db, ok := a.d.DB.(interface{ TableExists(string) bool })
	return pushBool(L, ok && db.TableExists(newPopper(L).str()))
}
