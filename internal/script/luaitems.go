// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

// getThingFromPos reserves these stack positions for lookups.
const (
	stackposTopThing    = 255 // Top creature or bottom movable item.
	stackposField       = 254
	stackposTopCreature = 253
)

func (e *scriptEnv) removeThing(uid uint32, item *world.Item) {
	delete(e.local, uid)
	e.d.removeUniqueThingIfCurrent(item)
}

func (e *scriptEnv) insertThing(uid uint32, t thing) {
	if e.local[uid].valid() {
		e.d.log("[Error - ScriptEnvironment::insertThing] Thing uid already taken\n")
		return
	}
	e.local[uid] = t
}

func registerItemAPI(a *luaAPI) {
	b := a.d.Binder
	_ = b.Set("", "doTransformItem", a.doTransformItem)
	_ = b.Set("", "getThingFromPos", a.getThingFromPos)
	_ = b.Set("", "doTeleportThing", a.doTeleportThing)
	_ = b.Set("", "isPlayerPzLocked", a.isPlayerPzLocked)
	_ = b.Set("", "doPlayerSendDefaultCancel", a.doPlayerSendDefaultCancel)
	_ = b.Set("", "doPlayerSendCancel", a.doPlayerSendCancel)
	_ = b.Set("", "getItemInfo", a.getItemInfo)
	_ = b.Set("", "getItemAttribute", a.getItemAttribute)
	_ = b.Set("", "hasItemProperty", a.hasItemProperty)
	_ = b.Set("", "getContainerSize", a.getContainerSize)
	_ = b.Set("", "getContainerItem", a.getContainerItem)
	_ = b.Set("", "doAddContainerItemEx", a.doAddContainerItemEx)
	_ = b.Set("", "getTileItemByType", a.getTileItemByType)
	_ = b.Set("", "getTopCreature", a.getTopCreature)
	_ = b.Set("", "getPlayerSlotItem", a.getPlayerSlotItem)
	_ = b.Set("", "getItemWeight", a.getItemWeight)
	_ = b.Set("", "doItemSetAttribute", a.doItemSetAttribute)
	_ = b.Set("", "doItemEraseAttribute", a.doItemEraseAttribute)
	_ = b.Set("", "getPlayerItemById", a.getPlayerItemByID)
	_ = b.Set("", "doRemoveItem", a.doRemoveItem)
	_ = b.Set("", "doDecayItem", a.doDecayItem)
	_ = b.Set("", "doCreateItem", a.doCreateItem)
	_ = b.Set("", "doCreateItemEx", a.doCreateItemEx)
	_ = b.Set("", "doRelocate", a.doRelocate)
	_ = b.Set("", "getThing", a.getThing)
	_ = b.Set("", "getTileThingByPos", a.getTileThingByPos)
	_ = b.Set("", "isContainer", a.isContainer)
	_ = b.Set("", "isMovable", a.isMovable)
	_ = b.Set("", "getHouseFromPos", a.getHouseFromPos)
	_ = b.Set("", "getHouseInfo", a.getHouseInfo)
	_ = b.Set("", "getHouseAccessList", a.getHouseAccessList)
	_ = b.Set("", "getTownTemplePosition", a.getTownTemplePosition)
}

func (a *luaAPI) getItemAttribute(L *lua.LState) int {
	p := newPopper(L)
	key := p.str()
	item := a.env(L).getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaGetItemAttribute", luaErrItemNotFound)
		L.Push(lua.LNil)
		return 1
	}
	attrs := item.Attributes()
	if value, ok := attrs.String(key); ok {
		text, _, _ := strings.Cut(value, "\x00")
		L.Push(lua.LString(text))
		return 1
	}
	if value, ok := attrs.Int(key); ok {
		return pushNum(L, float64(value))
	}
	if value, ok := attrs.Float(key); ok {
		return pushNum(L, float64(value))
	}
	if value, ok := attrs.Bool(key); ok {
		return pushBool(L, value)
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) doTransformItem(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	count := int32(-1)
	if params > 2 {
		count = int32(p.number())
	}
	newID := uint16(p.number())
	uid := p.uid()
	env := a.env(L)
	item := env.getItemByUID(uid)
	if item == nil {
		a.notFound("luaDoTransformItem", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if t := a.d.Items.Element(uint32(newID)); t != nil && t.Stackable && count > 100 {
		count = 100
	}
	if item.ID != newID || count != -1 && count != int32(item.SubType()) {
		env.linkGroundMutation(item)
	}
	newItem := a.d.WorldItems.TransformItem(item, newID, count)
	if item.IsRemoved() {
		env.removeThing(uid, item)
	}
	if newItem != nil && newItem != item {
		env.insertThing(uid, itemThing(newItem))
		if unique := newItem.UniqueID(); unique != 0 && newItem.Tile() != nil &&
			a.d.runtime().globalMap[uint32(unique)] != newItem {
			a.d.addUniqueThing(newItem)
		}
	}
	return pushBool(L, true)
}

func (a *luaAPI) doRemoveItem(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	count := int32(-1)
	if params > 1 {
		count = int32(p.number())
	}
	env := a.env(L)
	item := env.getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaDoRemoveItem", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if count != 0 {
		env.linkGroundMutation(item)
	}
	return pushBool(L, a.d.WorldItems.RemoveItem(item, count) == enums.RET_NOERROR)
}

func (e *scriptEnv) linkGroundMutation(item *world.Item) {
	for env := e; env != nil; env = env.bufferParent {
		for _, thing := range env.local {
			if thing.creature != nil {
				item.LinkScriptGroundMutation(thing.creature.ID())
			}
		}
	}
}

func (a *luaAPI) doDecayItem(L *lua.LState) int {
	item := a.env(L).getItemByUID(newPopper(L).uid())
	if item == nil {
		a.notFound("luaDoDecayItem", luaErrItemNotFound)
		return pushBool(L, false)
	}
	a.d.WorldItems.StartDecay(item)
	return pushBool(L, true)
}

func (a *luaAPI) getThingFromPos(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	displayError := true
	if params > 1 {
		displayError = p.number() != 0
	}
	pos, rawStack := p.position()
	stackpos := int16(rawStack)
	env := a.env(L)
	tile := a.d.Map.Tile(pos)
	if tile == nil {
		if displayError {
			a.notFound("luaGetThingFromPos", luaErrTileNotFound)
		}
		L.Push(pushThing(L, thing{}, env, 0))
		return 1
	}
	var found thing
	creature := func() {
		if c := tile.TopCreature(); c != nil {
			found = creatureThing(a.d.EntityLookup.WrapCreature(c))
		}
	}
	switch stackpos {
	case stackposTopThing:
		if c := tile.TopCreature(); c != nil {
			creature()
		} else if it := tile.TopDownItem(); it != nil && it.IsMoveable() {
			found = itemThing(it)
		}
	case stackposField:
		if it := tile.FieldItem(); it != nil {
			found = itemThing(it)
		}
	case stackposTopCreature:
		creature()
	default:
		if it, c := tile.GetThing(uint32(int32(stackpos))); it != nil {
			found = itemThing(it)
		} else if c != nil {
			found = creatureThing(a.d.EntityLookup.WrapCreature(c))
		}
	}
	L.Push(pushThing(L, found, env, env.addThing(found)))
	return 1
}

// Teleport flags use popNumber coercion, where Lua false becomes zero.
func (a *luaAPI) doTeleportThing(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	fullTeleport, pushMove := true, true
	if params > 3 {
		fullTeleport = p.number() != 0
	}
	if params > 2 {
		pushMove = p.number() != 0
	}
	pos, _ := p.position()
	target, ok := a.env(L).getThingByUID(p.uid())
	if !ok {
		a.notFound("luaDoTeleportThing", luaErrThingNotFound)
		return pushBool(L, false)
	}
	var ret enums.ReturnValue
	if target.creature != nil {
		ret = a.d.Map.TeleportThing(target.creature.ID(), nil, pos, pushMove, fullTeleport)
	} else {
		ret = a.d.Map.TeleportThing(0, target.item, pos, pushMove, fullTeleport)
	}
	return pushBool(L, ret == enums.RET_NOERROR)
}

func (a *luaAPI) isPlayerPzLocked(L *lua.LState) int {
	player := a.env(L).getPlayerByUID(newPopper(L).uid())
	if player == nil {
		a.errorEx("internalGetPlayerInfo", luaErrPlayerNotFound.String()+" when requesting player info #26")
		return pushBool(L, false)
	}
	return pushBool(L, player.IsPzLocked())
}

func (a *luaAPI) doPlayerSendDefaultCancel(L *lua.LState) int {
	p := newPopper(L)
	ret := enums.ReturnValue(p.uid())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoSendDefaultCancel", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	player.SendCancelMessage(ret)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerSendCancel(L *lua.LState) int {
	p := newPopper(L)
	text := p.str()
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerSendCancel", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	player.SendCancel(text)
	return pushBool(L, true)
}

func (a *luaAPI) getItemInfo(L *lua.LState) int {
	t := a.d.Items.Element(uint32(newPopper(L).number()))
	if t == nil {
		return pushBool(L, false)
	}
	tbl := L.NewTable()
	num := func(tb *lua.LTable, k string, v float64) { L.SetField(tb, k, lua.LNumber(v)) }
	flag := func(tb *lua.LTable, k string, v bool) { L.SetField(tb, k, lua.LBool(v)) }
	for _, f := range []struct {
		name string
		v    bool
	}{
		{"stopTime", t.StopTime}, {"showCount", t.ShowCount}, {"stackable", t.Stackable}, {"showDuration", t.ShowDuration},
		{"showCharges", t.ShowCharges}, {"showAttributes", t.ShowAttributes}, {"distRead", t.AllowDistRead},
		{"readable", t.CanReadText}, {"writable", t.CanWriteText}, {"forceSerialize", t.ForceSerialize},
		{"vertical", t.IsVertical}, {"horizontal", t.IsHorizontal}, {"hangable", t.IsHangable}, {"usable", t.Useable},
		{"movable", t.Moveable}, {"pickupable", t.Pickupable}, {"rotable", t.Rotable}, {"replacable", t.Replaceable},
		{"hasHeight", t.HasHeight}, {"blockSolid", t.BlockSolid}, {"blockPickupable", t.BlockPickupable},
		{"blockProjectile", t.BlockProjectile}, {"blockPathing", t.BlockPathFind}, {"allowPickupable", t.AllowPickupable},
		{"alwaysOnTop", t.AlwaysOnTop},
	} {
		flag(tbl, f.name, f.v)
	}
	floor := L.NewTable()
	for i := 1; i <= items.ChangeLast; i++ {
		floor.RawSetInt(i, lua.LBool(t.FloorChange[i-1]))
	}
	L.SetField(tbl, "floorChange", floor)
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"magicEffect", float64(t.MagicEffect)}, {"fluidSource", float64(t.FluidSource)}, {"weaponType", float64(t.WeaponType)},
		{"bedPartnerDirection", float64(t.BedPartnerDir)}, {"ammoAction", float64(t.AmmoAction)},
		{"combatType", float64(t.CombatType)}, {"corpseType", float64(t.CorpseType)}, {"shootType", float64(t.ShootType)},
		{"ammoType", float64(t.AmmoType)},
	} {
		num(tbl, f.name, f.v)
	}
	use := L.NewTable()
	num(use, "female", float64(t.TransformUseTo[items.SexFemale]))
	num(use, "male", float64(t.TransformUseTo[items.SexMale]))
	L.SetField(tbl, "transformUseTo", use)
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"transformToFree", float64(t.TransformToFree)}, {"transformEquipTo", float64(t.TransformEquipTo)},
		{"transformDeEquipTo", float64(t.TransformDeEquipTo)}, {"clientId", float64(t.ClientID)},
		{"maxItems", float64(t.MaxItems)}, {"slotPosition", float64(t.SlotPosition)},
		{"wieldPosition", float64(t.WieldPosition)}, {"speed", float64(t.Speed)}, {"maxTextLength", float64(t.MaxTextLen)},
		{"writeOnceItemId", float64(t.WriteOnceItemID)}, {"attack", float64(t.Attack)},
		{"extraAttack", float64(t.ExtraAttack)}, {"defense", float64(t.Defense)}, {"extraDefense", float64(t.ExtraDefense)},
		{"armor", float64(t.Armor)}, {"breakChance", float64(t.BreakChance)}, {"hitChance", float64(t.HitChance)},
		{"maxHitChance", float64(t.MaxHitChance)}, {"runeLevel", float64(t.RuneLevel)},
		{"runeMagicLevel", float64(t.RuneMagLevel)}, {"lightLevel", float64(t.LightLevel)},
		{"lightColor", float64(t.LightColor)}, {"decayTo", float64(t.DecayTo)}, {"rotateTo", float64(t.RotateTo)},
		{"alwaysOnTopOrder", float64(t.AlwaysOnTopOrder)}, {"shootRange", float64(t.ShootRange)},
		{"charges", float64(t.Charges)}, {"decayTime", float64(t.DecayTime)}, {"attackSpeed", float64(t.AttackSpeed)},
		{"wieldInfo", float64(t.WieldInfo)}, {"minRequiredLevel", float64(t.MinReqLevel)},
		{"minRequiredMagicLevel", float64(t.MinReqMagicLevel)}, {"worth", float64(t.Worth)},
		{"levelDoor", float64(t.LevelDoor)},
	} {
		num(tbl, f.name, f.v)
	}
	for _, f := range []struct{ name, v string }{
		{"name", t.Name}, {"plural", t.PluralName}, {"article", t.Article}, {"description", t.Description},
		{"runeSpellName", t.RuneSpellName}, {"vocationString", t.VocationString},
	} {
		L.SetField(tbl, f.name, lua.LString(f.v))
	}
	ab := L.NewTable()
	for _, f := range []struct {
		name string
		v    bool
	}{
		{"manaShield", t.Abilities.ManaShield}, {"invisible", t.Abilities.Invisible},
		{"regeneration", t.Abilities.Regeneration}, {"preventLoss", t.Abilities.PreventLoss},
		{"preventDrop", t.Abilities.PreventDrop},
	} {
		flag(ab, f.name, f.v)
	}
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"elementType", float64(t.Abilities.ElementType)}, {"elementDamage", float64(t.Abilities.ElementDamage)},
		{"speed", float64(t.Abilities.Speed)}, {"healthGain", float64(t.Abilities.HealthGain)},
		{"healthTicks", float64(t.Abilities.HealthTicks)}, {"manaGain", float64(t.Abilities.ManaGain)},
		{"manaTicks", float64(t.Abilities.ManaTicks)}, {"conditionSuppressions", float64(t.Abilities.ConditionSuppressions)},
	} {
		num(ab, f.name, f.v)
	}
	L.SetField(tbl, "abilities", ab)
	num(tbl, "group", float64(t.Group))
	num(tbl, "type", float64(t.Type))
	num(tbl, "weight", float64(t.Weight))
	L.Push(tbl)
	return 1
}

func (a *luaAPI) doCreateItem(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	pos, _ := p.position()
	count := uint32(1)
	if params > 2 {
		count = p.uid()
	}
	itemID := p.uid()
	host := a.d.WorldItems
	var last *world.Item
	var result world.CreateItemResult
	if itemID > 0xFFFF {
		// The item type lookup uses int32, while Item::CreateItem narrows the ID to uint16.
		if a.d.Map.Tile(pos) == nil {
			result = world.CreateItemMissingTile
		} else {
			result = world.CreateItemPlaced
			// std::max operates on uint32 before assignment to a signed item count.
			for n := int32(max(uint32(1), count)); n > 0; n-- {
				if last, result = host.CreateItemAt(uint16(itemID), 1, pos); result != world.CreateItemPlaced {
					break
				}
			}
		}
	} else {
		last, result = host.CreateItemAt(uint16(itemID), count, pos)
	}
	switch result {
	case world.CreateItemMissingTile:
		a.notFound("luaDoCreateItem", luaErrTileNotFound)
		return pushBool(L, false)
	case world.CreateItemUnknownItem:
		a.notFound("luaDoCreateItem", luaErrItemNotFound)
		return pushBool(L, false)
	case world.CreateItemAddRefused:
		return pushBool(L, false)
	}
	if last != nil {
		return pushNum(L, float64(a.env(L).addThing(itemThing(last))))
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) doCreateItemEx(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	count := uint32(0)
	if params > 1 {
		count = p.uid()
	}
	itemID := p.uid()
	var item *world.Item
	if t := a.d.Items.Element(itemID); t != nil {
		if t.Stackable && count > 100 {
			count = 100
		}
		item = a.d.WorldItems.CreateItem(uint16(itemID), uint16(count))
	}
	if item == nil {
		a.notFound("luaDoCreateItemEx", luaErrItemNotFound)
		return pushBool(L, false)
	}
	env := a.env(L)
	env.addVirtual(item)
	return pushNum(L, float64(env.addThing(itemThing(item))))
}

func (a *luaAPI) doRelocate(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	unmovable, creatures := true, true
	if params > 3 {
		unmovable = p.number() != 0
	}
	if params > 2 {
		creatures = p.number() != 0
	}
	to, _ := p.position()
	from, _ := p.position()
	host := a.d.Map
	if host.Tile(from) == nil || host.Tile(to) == nil {
		a.notFound("luaDoRelocate", luaErrTileNotFound)
		return pushBool(L, false)
	}
	host.Relocate(from, to, creatures, unmovable)
	return pushBool(L, true)
}

func (a *luaAPI) getThing(L *lua.LState) int {
	uid := newPopper(L).uid()
	env := a.env(L)
	if t, ok := env.getThingByUID(uid); ok {
		L.Push(pushThing(L, t, env, uid))
		return 1
	}
	a.notFound("luaGetThing", luaErrThingNotFound)
	L.Push(pushThing(L, thing{}, env, 0))
	return 1
}

func (a *luaAPI) getTileThingByPos(L *lua.LState) int {
	pos, rawStack := newPopper(L).position()
	stackpos := int16(rawStack)
	env := a.env(L)
	tile := a.d.Map.Tile(pos)
	switch {
	case tile == nil && stackpos == -1:
		return pushNum(L, -1)
	case tile == nil:
		L.Push(pushThing(L, thing{}, env, 0))
		return 1
	case stackpos == -1:
		return pushNum(L, float64(tile.ThingCount()))
	}
	var found thing
	if it, c := tile.GetThing(uint32(int32(stackpos))); it != nil {
		found = itemThing(it)
	} else if c != nil {
		found = creatureThing(a.d.EntityLookup.WrapCreature(c))
	}
	L.Push(pushThing(L, found, env, env.addThing(found)))
	return 1
}

func (a *luaAPI) isContainer(L *lua.LState) int {
	return pushBool(L, a.env(L).getContainerByUID(newPopper(L).uid()) != nil)
}

func (a *luaAPI) isMovable(L *lua.LState) int {
	t, ok := a.env(L).getThingByUID(newPopper(L).uid())
	switch {
	case !ok:
		return pushBool(L, false)
	case t.item != nil:
		return pushBool(L, t.item.IsMoveable())
	}
	return pushBool(L, t.creature.IsPushable())
}

func (a *luaAPI) getHouseFromPos(L *lua.LState) int {
	pos, _ := newPopper(L).position()
	tile := a.d.Map.Tile(pos)
	if tile == nil {
		a.notFound("luaGetHouseFromPos", luaErrTileNotFound)
		return pushBool(L, false)
	}
	if house := tile.House(); house != nil {
		return pushNum(L, float64(house.ID()))
	}
	return pushBool(L, false)
}

func (a *luaAPI) getHouseInfo(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	displayError := true
	if params > 1 {
		displayError = p.number() != 0
	}
	house := a.d.Housing.HouseByID(p.uid())
	if house == nil {
		if displayError {
			a.notFound("luaGetHouseInfo", luaErrHouseNotFound)
		}
		return pushBool(L, false)
	}
	t := L.NewTable()
	// Lua's setField narrows these values to int32.
	num := func(k string, v int32) { L.SetField(t, k, lua.LNumber(v)) }
	num("id", int32(house.ID()))
	L.SetField(t, "name", lua.LString(house.Name()))
	num("owner", int32(house.Owner()))
	L.SetField(t, "entry", pushPosition(L, house.Entry(), 0))
	num("rent", int32(house.Rent()))
	num("price", int32(house.Price()))
	num("town", int32(house.TownID()))
	num("paidUntil", int32(house.PaidUntil()))
	num("warnings", int32(house.Warnings()))
	num("lastWarning", int32(house.LastWarning()))
	L.SetField(t, "guildHall", lua.LBool(house.IsGuild()))
	num("size", int32(house.Size()))
	positions := func(list []position.Position) *lua.LTable {
		tbl := L.NewTable()
		for i, pos := range list {
			tbl.RawSetInt(i+1, pushPosition(L, pos, 0))
		}
		return tbl
	}
	L.SetField(t, "doors", positions(house.DoorPositions()))
	L.SetField(t, "beds", positions(house.BedPositions()))
	tiles := make([]position.Position, 0, len(house.Tiles()))
	for _, tile := range house.Tiles() {
		tiles = append(tiles, tile.Position())
	}
	L.SetField(t, "tiles", positions(tiles))
	L.Push(t)
	return 1
}

func (a *luaAPI) getHouseAccessList(L *lua.LState) int {
	p := newPopper(L)
	listID := p.uid()
	house := a.d.Housing.HouseByID(p.uid())
	if house == nil {
		a.notFound("luaGetHouseAccessList", luaErrHouseNotFound)
		L.Push(lua.LNil)
		return 1
	}
	if text, ok := house.AccessList(listID); ok {
		L.Push(lua.LString(text))
	} else {
		L.Push(lua.LNil)
	}
	return 1
}

func (a *luaAPI) getTownTemplePosition(L *lua.LState) int {
	if pos, ok := a.d.Map.Temple((&popper{L: L, i: 1}).uid()); ok {
		L.Push(pushPosition(L, pos, 255))
		return 1
	}
	return pushBool(L, false)
}
