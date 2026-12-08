// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Hooks dispatches game events to the script systems registered for them.
type Hooks struct {
	m *ScriptManager
	d *Deps
}

var (
	_ world.GameScripts             = (*Hooks)(nil)
	_ world.TileItemObserver        = (*Hooks)(nil)
	_ world.TalkActionSourceScripts = (*Hooks)(nil)
)

// NewHooks creates a dispatcher for the script systems provided by the manager.
func NewHooks(m *ScriptManager) *Hooks { return &Hooks{m: m, d: m.deps} }

// AddUniqueThing registers an item with the script environment by its unique ID.
func (h *Hooks) AddUniqueThing(item *world.Item) { h.d.addUniqueThing(item) }

// RemoveUniqueThing unregisters an item by its unique ID.
func (h *Hooks) RemoveUniqueThing(item *world.Item) { h.d.removeUniqueThing(item) }

// RemoveUniqueThingIfCurrent unregisters the unique ID if it still refers to the given item.
func (h *Hooks) RemoveUniqueThingIfCurrent(item *world.Item) {
	h.d.removeUniqueThingIfCurrent(item)
}

// OnLogin runs the player's login scripts and reports whether login may proceed.
func (h *Hooks) OnLogin(p *world.Player) bool {
	if h.d.EntityLookup == nil {
		return true
	}
	return h.m.CreatureEvents.playerLogin(h.d.EntityLookup.WrapPlayer(p))
}

// OnLogout runs the player's logout scripts and reports whether logout may proceed.
func (h *Hooks) OnLogout(p *world.Player, force bool) bool {
	if h.d.EntityLookup == nil {
		return true
	}
	return h.m.CreatureEvents.playerLogout(h.d.EntityLookup.WrapPlayer(p), force)
}

// OnThink runs the creature's think events for the given interval.
func (h *Hooks) OnThink(c *world.Creature, interval uint32) {
	if h.d.EntityLookup == nil {
		return
	}
	h.m.CreatureEvents.creatureThink(h.d.EntityLookup.WrapCreature(c), interval)
}

// OnTalkAction dispatches a player's words to the registered talk actions.
func (h *Hooks) OnTalkAction(p *world.Player, channelID uint16, words string, ignoreAccess bool) bool {
	return h.OnTalkActionFrom(p, channelID, words, ignoreAccess, tools.NameSourceInternal)
}

// OnTalkActionFrom carries the origin of a talk action argument to name lookups.
func (h *Hooks) OnTalkActionFrom(p *world.Player, channelID uint16, words string, ignoreAccess bool, source tools.NameSource) bool {
	if h.d.EntityLookup == nil {
		return false
	}
	return h.m.TalkActions.onPlayerSayFrom(h.d.EntityLookup.WrapPlayer(p), channelID, words, ignoreAccess, source)
}

// OnSpellSay checks a player's words for an instant spell and attempts to cast it.
func (h *Hooks) OnSpellSay(p *world.Player, words string) enums.ReturnValue {
	if h.d.EntityLookup == nil {
		return enums.RET_NOTPOSSIBLE
	}
	return h.m.Spells.onPlayerSay(h.d.EntityLookup.WrapPlayer(p), words)
}

// OnCreatureMove runs the step events associated with a creature's movement between tiles.
func (h *Hooks) OnCreatureMove(actor, creature *world.Creature, from, to *world.Tile, stepping bool) uint32 {
	if h.d.EntityLookup == nil || creature == nil {
		return 1
	}
	var wrappedActor Creature
	if actor != nil {
		wrappedActor = h.d.EntityLookup.WrapCreature(actor)
	}
	return h.m.MoveEvents.onCreatureMove(wrappedActor, h.d.EntityLookup.WrapCreature(creature), creature, from, to, stepping)
}

// OnRecord notifies scripts when the online player record changes.
func (h *Hooks) OnRecord(current, old uint32, p *world.Player) {
	if h.d.EntityLookup == nil {
		return
	}
	h.m.GlobalEvents.record(current, old, h.d.EntityLookup.WrapPlayer(p))
}

// Weapon returns the combat specification for the given weapon item ID.
func (h *Hooks) Weapon(itemID uint16) *world.WeaponSpec { return h.m.Weapons.Spec(itemID) }

// OnUseWeapon runs the registered weapon script for the attack.
func (h *Hooks) OnUseWeapon(p *world.Player, w *world.WeaponSpec, target *world.Creature, pos position.Position) {
	if h.d.EntityLookup == nil || w == nil {
		return
	}
	v := luaVariant{kind: variantTargetPosition, pos: pos}
	if target != nil {
		wrapped := h.d.EntityLookup.WrapCreature(target)
		if wrapped == nil {
			return
		}
		v = luaVariant{kind: variantNumber, number: wrapped.ID()}
	}
	h.m.Weapons.onUseWeapon(h.d.EntityLookup.WrapPlayer(p), w.ID, v)
}

// HasEquipEvent reports whether both equip and unequip events are registered for the item.
func (h *Hooks) HasEquipEvent(it *world.Item) bool {
	if it == nil {
		return false
	}
	m := h.m.MoveEvents
	return m.stepItemEvent(it, MoveEventEquip) != nil && m.stepItemEvent(it, MoveEventDeEquip) != nil
}

// HasAction reports whether an action is registered for the item.
func (h *Hooks) HasAction(it *world.Item) bool {
	return it != nil && h.m.Actions.getAction(it, actionAny) != nil
}

// UseItem dispatches an action for an item used without a separate target.
func (h *Hooks) UseItem(p *world.Player, it *world.Item, pos position.PositionEx, creatureID uint32) bool {
	if h.d.EntityLookup == nil || it == nil {
		return false
	}
	return h.m.Actions.useItem(h.d.EntityLookup.WrapPlayer(p), it, pos, creatureID)
}

// UseItemEx dispatches an item action with a target, including uses triggered by a hotkey.
func (h *Hooks) UseItemEx(p *world.Player, it *world.Item, from, to position.PositionEx, isHotkey bool, creatureID uint32) enums.ReturnValue {
	if h.d.EntityLookup == nil || it == nil {
		return enums.RET_CANNOTUSETHISOBJECT
	}
	return h.m.Actions.useItemEx(h.d.EntityLookup.WrapPlayer(p), it, from, to, isHotkey, creatureID)
}

// CanUseItem checks whether the player can use an item from the given position.
func (h *Hooks) CanUseItem(p *world.Player, it *world.Item, pos position.Position) enums.ReturnValue {
	if h.d.EntityLookup == nil || it == nil {
		return enums.RET_NOERROR
	}
	return h.m.Actions.canUseItem(h.d.EntityLookup.WrapPlayer(p), pos, it)
}

// OnPlayerEquip runs the equip event for the item and slot.
func (h *Hooks) OnPlayerEquip(p *world.Player, it *world.Item, slot world.Slot, isCheck bool) bool {
	if h.d.EntityLookup == nil || it == nil {
		return true
	}
	return h.m.MoveEvents.onPlayerEquip(h.d.EntityLookup.WrapPlayer(p), it, slot, isCheck)
}

// OnPlayerDeEquip runs the unequip event for the item and slot.
func (h *Hooks) OnPlayerDeEquip(p *world.Player, it *world.Item, slot world.Slot, isRemoval bool) bool {
	if h.d.EntityLookup == nil || it == nil {
		return true
	}
	return h.m.MoveEvents.onPlayerDeEquip(h.d.EntityLookup.WrapPlayer(p), it, slot, isRemoval)
}

// ItemMoveCallbackCount tracks callbacks on the game queue.
func (h *Hooks) ItemMoveCallbackCount() uint64 { return h.m.MoveEvents.itemMoveCallbacks }

// OnItemMove runs movement events for an item entering or leaving a tile.
func (h *Hooks) OnItemMove(actor *world.Creature, it *world.Item, t *world.Tile, isAdd bool) uint32 {
	if h.d.EntityLookup == nil || it == nil || t == nil {
		return 1
	}
	var wrapped Creature
	if actor != nil {
		wrapped = h.d.EntityLookup.WrapCreature(actor)
	}
	if isAdd {
		h.m.MoveEvents.onAddTileItem(t, it)
	} else {
		h.m.MoveEvents.onRemoveTileItem(t, it)
	}
	return h.m.MoveEvents.onItemMove(wrapped, it, t, isAdd)
}

// Global move-item handlers run in order and may veto the move.
func (h *Hooks) OnMoveItem(actor *world.Creature, it *world.Item, from, to position.Position) bool {
	if h.d.EntityLookup == nil {
		return true
	}
	return h.m.CreatureEvents.executeMoveItems(h.wrapCreature(actor), it, from, to)
}

// OnPush runs the pushing player's events and reports whether they allow the push.
func (h *Hooks) OnPush(actor, target *world.Creature) bool {
	if h.d.EntityLookup == nil || actor == nil {
		return true
	}
	wrapped := h.wrapCreature(actor)
	player := wrapped.AsPlayer()
	if player == nil {
		return true
	}
	denied, targetWrapped := false, h.wrapCreature(target)
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(wrapped, CreatureEventPush) {
		if !ev.executePush(player, targetWrapped) && !denied {
			denied = true
		}
	}
	return !denied
}

// OnTarget runs the events for a creature choosing a target.
func (h *Hooks) OnTarget(actor, target *world.Creature) bool {
	if h.d.EntityLookup == nil || actor == nil {
		return true
	}
	attacker, victim := h.wrapCreature(actor), h.wrapCreature(target)
	allowed := true
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(attacker, CreatureEventTarget) {
		// Preserve uint32 creature UIDs in both event execution modes.
		if !ev.execEvent("CreatureEvent::executeTarget", attacker.Position(),
			func(env *scriptEnv) string {
				return fmt.Sprintf("local cid = %d\nlocal target = %d\n",
					env.addThing(creatureThing(attacker)), env.addThing(creatureThing(victim)))
			},
			func(L *lua.LState, env *scriptEnv) int {
				L.Push(lua.LNumber(env.addThing(creatureThing(attacker))))
				L.Push(lua.LNumber(env.addThing(creatureThing(victim))))
				return 2
			}) {
			allowed = false
		}
	}
	return allowed
}

func (h *Hooks) allowCreatureEvents(actor *world.Creature, kind CreatureEventType, run func(*CreatureEvent, Creature) bool) bool {
	if h.d.EntityLookup == nil || actor == nil {
		return true
	}
	creature := h.wrapCreature(actor)
	allowed := true
	var registered [4]*CreatureEvent
	for _, event := range h.m.CreatureEvents.appendCreatureEvents(registered[:0], creature, kind) {
		if !run(event, creature) {
			allowed = false
		}
	}
	return allowed
}

// OnDirection runs direction events when a creature turns.
func (h *Hooks) OnDirection(actor *world.Creature, next position.Direction) bool {
	return h.allowCreatureEvents(actor, CreatureEventDirection, func(event *CreatureEvent, creature Creature) bool {
		return event.executeDirection(creature, actor.Direction(), next)
	})
}

// OnOutfit runs outfit events when a creature changes appearance.
func (h *Hooks) OnOutfit(actor *world.Creature, next enums.Outfit) bool {
	return h.allowCreatureEvents(actor, CreatureEventOutfit, func(event *CreatureEvent, creature Creature) bool {
		return event.executeOutfit(creature, actor.CurrentOutfit(), next)
	})
}

// OnStatsChange runs events for a pending health or mana change.
func (h *Hooks) OnStatsChange(victim, attacker *world.Creature, kind uint32, combat enums.CombatType, value int32) bool {
	return h.allowCreatureEvents(victim, CreatureEventStatsChange, func(event *CreatureEvent, creature Creature) bool {
		return event.executeStatsChange(creature, h.wrapCreature(attacker), kind, combat, value)
	})
}

// OnAreaCombat runs events for combat affecting a tile.
func (h *Hooks) OnAreaCombat(caster *world.Creature, tile *world.Tile, aggressive bool) bool {
	return h.allowCreatureEvents(caster, CreatureEventCombatArea, func(event *CreatureEvent, creature Creature) bool {
		return event.executeCombatArea(creature, tile, aggressive)
	})
}

// OnCombat runs events for combat between two creatures.
func (h *Hooks) OnCombat(attacker, target *world.Creature) bool {
	return h.allowCreatureEvents(attacker, CreatureEventCombat, func(event *CreatureEvent, creature Creature) bool {
		return event.executeCombat(creature, h.wrapCreature(target))
	})
}

// OnAttack runs the actor's attack events and can clear its target.
func (h *Hooks) OnAttack(actor *world.Creature, clearTarget func()) {
	if h.d.EntityLookup == nil || actor == nil {
		return
	}
	creature := h.wrapCreature(actor)
	if creature.Target() == nil {
		return
	}
	var registered [4]*CreatureEvent
	for _, event := range h.m.CreatureEvents.appendCreatureEvents(registered[:0], creature, CreatureEventAttack) {
		if !event.executeAttack(creature, creature.Target()) && creature.Target() != nil {
			clearTarget()
		}
	}
}

// OnFollow runs follow events for the creature starting to follow a target.
func (h *Hooks) OnFollow(actor, target *world.Creature) bool {
	if target == nil {
		return true
	}
	return h.allowCreatureEvents(actor, CreatureEventFollow, func(event *CreatureEvent, creature Creature) bool {
		return event.executeFollow(creature, h.wrapCreature(target))
	})
}

// OnPrepareDeath runs events before applying a creature's death.
func (h *Hooks) OnPrepareDeath(v *world.Creature, killers []world.DeathEntry) bool {
	if h.d.EntityLookup == nil || v == nil {
		return true
	}
	wrapped := h.wrapCreature(v)
	denied := false
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(wrapped, CreatureEventPrepareDeath) {
		if !ev.executePrepareDeath(wrapped, killers) && !denied {
			denied = true
		}
	}
	return !denied
}

// OnKill runs the killer's events for a creature it killed.
func (h *Hooks) OnKill(killer, victim *world.Creature, entry world.DeathEntry) bool {
	if h.d.EntityLookup == nil || killer == nil {
		return true
	}
	wrappedKiller, wrappedVictim := h.wrapCreature(killer), h.wrapCreature(victim)
	events := h.m.CreatureEvents.creatureEventsOf(wrappedKiller, CreatureEventKill)
	ret := true
	for _, ev := range events {
		if !ev.executeKill(wrappedKiller, wrappedVictim, entry) && ret {
			ret = false
		}
	}
	return ret || !entry.Last
}

// OnDeath runs the creature's death events.
func (h *Hooks) OnDeath(v *world.Creature, corpse *world.Item, killers []world.DeathEntry) bool {
	if h.d.EntityLookup == nil || v == nil {
		return true
	}
	wrapped := h.wrapCreature(v)
	denied := false
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(wrapped, CreatureEventDeath) {
		if !ev.executeDeath(wrapped, corpse, killers) && !denied {
			denied = true
		}
	}
	return !denied
}

// OnMailReceive runs the events for a player receiving mail.
func (h *Hooks) OnMailReceive(receiver, sender *world.Player, item *world.Item, openBox bool) bool {
	if env := h.d.currentEnv(); env != nil {
		delete(env.virtual, item)
	}
	return h.dispatchMail(receiver, sender, item, openBox, CreatureEventMailReceive)
}

// OnMailSend runs the events for a player sending mail.
func (h *Hooks) OnMailSend(sender, receiver *world.Player, item *world.Item, openBox bool) bool {
	return h.dispatchMail(sender, receiver, item, openBox, CreatureEventMailSend)
}

func (h *Hooks) dispatchMail(owner, other *world.Player, item *world.Item, openBox bool, eventType CreatureEventType) bool {
	if h.d.EntityLookup == nil || owner == nil {
		return true
	}
	player := h.d.EntityLookup.WrapPlayer(owner)
	if player == nil || player.ID() == 0 {
		return true
	}
	var counterpart Player
	if other != nil {
		counterpart = h.d.EntityLookup.WrapPlayer(other)
	}
	result := true
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(player, eventType) {
		if !ev.executeMail(player, counterpart, item, openBox) {
			result = false
		}
	}
	return result
}

func (h *Hooks) wrapCreature(c *world.Creature) Creature {
	if c == nil {
		return nil
	}
	return h.d.EntityLookup.WrapCreature(c)
}
