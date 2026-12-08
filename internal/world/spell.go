// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// SpellRules contains the InstantSpell XML rules needed by the self-target path.
type SpellRules struct {
	Name                                                                                                            string
	Enabled, Aggressive, Premium, Learnable, NeedWeapon, NeedTarget, NeedDirection, BlockingCreature, BlockingSolid bool
	Rune                                                                                                            bool
	BlockWalls                                                                                                      bool
	LimitRange                                                                                                      int32
	Level, MagicLevel, Mana, ManaPercent, Soul, Range                                                               int32
	Exhaustion                                                                                                      uint32
	Vocations                                                                                                       map[int32]bool
}

func (r SpellRules) manaCost(p *Player) int32 {
	if p != nil && r.ManaPercent != 0 {
		return percentManaCost(p.MaxMana(), r.ManaPercent)
	}
	return max(0, r.Mana)
}

func percentManaCost(maxMana, percent int32) int32 {
	if maxMana <= 0 || percent <= 0 {
		return 0
	}
	return int32(min(int64(maxMana)*int64(percent)/100, math.MaxInt32))
}

func (r SpellRules) exhaustType() uint32 {
	if r.Aggressive {
		return exhaustCombat
	}
	return exhaustHealing
}

// CheckSelfSpell checks whether the player can cast the spell on themself.
func (g *Game) CheckSelfSpell(pid uint32, r SpellRules) bool {
	g.assertOnQueue("CheckSelfSpell")
	p := g.livePlayer(pid)
	if p == nil || !g.checkSpell(p, r) {
		return false
	}
	refuse := func(rv enums.ReturnValue) bool {
		p.SendCancelMessage(rv)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	ignorePZ := p.HasFlag(enums.PlayerFlag_IgnoreProtectionZone)
	pos := p.Position()
	t := g.Map.TileAt(pos)
	if t == nil {
		t = newTile(pos, false, nil)
		g.SetTile(pos.X, pos.Y, uint16(pos.Z), t)
	}
	switch {
	case t.hasProperty(BLOCKPROJECTILE) || t.floorChange(items.ChangeNone) || t.HasFlag(TILESTATE_TELEPORT):
		return refuse(enums.RET_NOTENOUGHROOM)
	case r.Aggressive && !ignorePZ && t.HasFlag(TILESTATE_PROTECTIONZONE):
		return refuse(enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE)
	case r.BlockingCreature || r.BlockingSolid && t.hasProperty(BLOCKSOLID):
		return refuse(enums.RET_NOTENOUGHROOM)
	case r.Aggressive && p.Skull() == enums.SKULL_BLACK && !r.NeedTarget:
		return refuse(enums.RET_YOUMAYNOTCASTAREAONBLACKSKULL)
	case r.Aggressive && r.NeedTarget && !inPvPZone(&p.Creature, &p.Creature) && p.SkullType(&p.Creature) == enums.SKULL_NONE:
		if p.secure == SECUREMODE_ON {
			return refuse(enums.RET_TURNSECUREMODETOATTACKUNMARKEDPLAYERS)
		}
		if p.Skull() == enums.SKULL_BLACK {
			return refuse(enums.RET_YOUMAYNOTATTACKTHISPLAYER)
		}
	}
	return true
}

func (g *Game) checkSpell(p *Player, r SpellRules) bool {
	if p.HasFlag(enums.PlayerFlag_CannotUseSpells) {
		return false
	}
	refuse := func(rv enums.ReturnValue) bool {
		p.SendCancelMessage(rv)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	ignorePZ := p.HasFlag(enums.PlayerFlag_IgnoreProtectionZone)
	if !p.HasFlag(enums.PlayerFlag_IgnoreSpellCheck) {
		switch {
		case !r.Enabled:
			return false
		case r.Aggressive && !ignorePZ && p.combatZone() == TILESTATE_PROTECTIONZONE:
			p.SendCancelMessage(enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE)
			return false
		case !p.HasFlag(enums.PlayerFlag_HasNoExhaustion) && p.HasCondition(conditionExhaust, r.exhaustType()):
			if r.Rune { // Only instant spells send POFF on this path.
				p.SendCancelMessage(enums.RET_YOUAREEXHAUSTED)
				return false
			}
			return refuse(enums.RET_YOUAREEXHAUSTED)
		case r.Premium && !p.IsPremium():
			return refuse(enums.RET_YOUNEEDPREMIUMACCOUNT)
		case int32(p.level) < r.Level:
			return refuse(enums.RET_NOTENOUGHLEVEL)
		case int32(p.MagicLevel()) < r.MagicLevel:
			return refuse(enums.RET_NOTENOUGHMAGICLEVEL)
		case p.mana < r.manaCost(p) && !p.HasFlag(enums.PlayerFlag_HasInfiniteMana):
			return refuse(enums.RET_NOTENOUGHMANA)
		case p.Soul() < r.Soul && !p.HasFlag(enums.PlayerFlag_HasInfiniteSoul):
			return refuse(enums.RET_NOTENOUGHSOUL)
		case !r.Rune && r.Learnable && !p.learnedSpell(r.Name):
			return refuse(enums.RET_YOUNEEDTOLEARNTHISSPELL)
		}
		if len(r.Vocations) != 0 {
			if _, ok := r.Vocations[int32(p.vocationID)]; !ok {
				return refuse(enums.RET_YOURVOCATIONCANNOTUSETHISSPELL)
			}
		}
		if r.NeedWeapon && !p.spellWeapon() {
			return refuse(enums.RET_YOUNEEDAWEAPONTOUSETHISSPELL)
		}
	}
	return true
}

// LearnInstantSpell adds an instant spell to the player's learned spells.
func (p *Player) LearnInstantSpell(name string) {
	if p.rec != nil && !p.learnedSpell(name) {
		p.rec.Spells = append(p.rec.Spells, name)
	}
}

// LearnedSpell reports whether the player has learned the named instant spell.
func (p *Player) LearnedSpell(name string) bool { return p.learnedSpell(name) }

func (p *Player) learnedSpell(name string) bool {
	if p.HasFlag(enums.PlayerFlag_CannotUseSpells) {
		return false
	}
	if p.HasFlag(enums.PlayerFlag_IgnoreSpellCheck) {
		return true
	}
	name = tools.ToLower(cstr(name))
	return p.rec != nil && slices.ContainsFunc(p.rec.Spells, func(s string) bool {
		return tools.ToLower(cstr(s)) == name
	})
}

func (p *Player) spellWeapon() bool {
	for _, it := range p.inventory[SLOT_RIGHT : SLOT_LEFT+1] {
		if it == nil {
			continue
		}
		switch it.Type().WeaponType {
		case enums.WEAPON_SWORD, enums.WEAPON_CLUB, enums.WEAPON_AXE, enums.WEAPON_FIST:
			return true
		case enums.WEAPON_DIST, enums.WEAPON_WAND:
			return false
		}
	}
	return false
}

// PostSpell applies the costs and cooldowns of a successful cast.
func (g *Game) PostSpell(pid uint32, r SpellRules) {
	g.assertOnQueue("PostSpell")
	if p := g.livePlayer(pid); p != nil {
		g.postSpell(p, r, true, true)
	}
}

// Apply aggressive combat state only for a finished cast. Spend mana and soul only when paying costs.
func (g *Game) postSpell(p *Player, r SpellRules, finishedCast, payCost bool) {
	if finishedCast {
		if !p.HasFlag(enums.PlayerFlag_HasNoExhaustion) && r.Exhaustion > 0 {
			p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: r.exhaustType(), Ticks: int32(r.Exhaustion)})
		}
		if r.Aggressive {
			p.addInFight()
		}
	}
	if payCost {
		g.paySpellCost(p, uint32(r.manaCost(p)), uint32(max(0, r.Soul)))
	}
}

// paySpellCost ports Spell::postSpell(Player*, uint32_t, uint32_t).
// Reject costs outside the signed range before forming the resource deltas.
func (g *Game) paySpellCost(p *Player, mana, soul uint32) {
	if mana > 0 && mana <= math.MaxInt32 {
		p.changeMana(-int32(mana))
		if !p.HasFlag(enums.PlayerFlag_NotGainMana) && (p.combatZone() != TILESTATE_HARDCOREZONE || g.cfgBool(config.PvpzoneAddmanaspent)) {
			p.addCombatManaSpent(uint64(mana))
		}
	}
	if soul > 0 && soul <= math.MaxInt32 {
		p.changeSoul(-int32(soul))
	}
}

func (p *Player) addCombatManaSpent(cost uint64) {
	p.addManaSpent(cost, true)
}

// AddSpentMana accepts an unsigned 32-bit mana amount from Lua.
func (p *Player) AddSpentMana(cost uint32, multiplier bool) {
	p.addManaSpent(uint64(cost), multiplier)
}

func (p *Player) addManaSpent(cost uint64, multiplier bool) {
	if cost == 0 {
		return
	}
	if p.vocation == nil {
		p.manaSpent += min(cost, math.MaxUint64-p.manaSpent)
		return
	}
	if p.magLevel == math.MaxUint32 {
		return
	}
	if multiplier {
		cost = uint64(float64(cost) * p.skillRates[enums.SKILL__MAGLEVEL] * p.g.cfgDouble(config.RateMagic))
	}
	advance := false
	current := p.vocation.ReqMana(p.magLevel)
	next := p.vocation.ReqMana(p.magLevel + 1)
	if next == 0 || current > next {
		return
	}
	for next != 0 && current <= next {
		total := p.manaSpent + min(cost, math.MaxUint64-p.manaSpent)
		if total < next {
			p.manaSpent = total
			break
		}
		cost = total - next
		p.manaSpent = 0
		level := p.magLevel + 1
		p.magLevel = level
		advance = true
		p.SendTextMessage(enums.MSG_EVENT_ADVANCE, fmt.Sprintf("You advanced to magic level %d.", level))
		p.executeAdvanceEvents(enums.SKILL__MAGLEVEL, level-1, level)
		if p.vocation == nil || p.magLevel == math.MaxUint32 {
			next = 0
			break
		}
		next = p.vocation.ReqMana(p.magLevel + 1)
		// A callback that changes the level owns the new progression state.
		if p.magLevel != level {
			break
		}
		current = p.vocation.ReqMana(level)
	}
	pct := percentLevel(p.manaSpent, next)
	if advance || pct != p.magLevelPct {
		p.magLevelPct = pct
		p.sendCombatStats()
	}
}

// SaySpell sends the spell's speech text using the player's ghost visibility.
func (g *Game) SaySpell(pid uint32, class enums.SpeakClasses, text string, pos *position.Position) bool {
	g.assertOnQueue("SaySpell")
	p := g.livePlayer(pid)
	return p != nil && g.creatureSayAt(&p.Creature, class, text, p.IsGhost(), pos)
}

// CheckRuneSpell checks the requirements and target of a rune spell.
func (g *Game) CheckRuneSpell(pid uint32, r SpellRules, to position.Position) bool {
	g.assertOnQueue("CheckRuneSpell")
	p := g.livePlayer(pid)
	if p == nil || !g.checkSpell(p, r) {
		return false
	}
	if to.X == 0xFFFF {
		return true
	}
	refuse := func(rv enums.ReturnValue) bool {
		p.SendCancelMessage(rv)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	switch pz := p.Position().Z; {
	case pz > to.Z:
		return refuse(enums.RET_FIRSTGOUPSTAIRS)
	case pz < to.Z:
		return refuse(enums.RET_FIRSTGODOWNSTAIRS)
	}
	tile := g.Map.TileAt(to)
	if tile == nil {
		return refuse(enums.RET_NOTPOSSIBLE)
	}
	if r.Range != -1 && !g.canThrowObjectTo(p.Position(), to, true, r.Range, r.Range) {
		return refuse(enums.RET_DESTINATIONOUTOFREACH)
	}
	if rv := g.canDoCombatTile(&p.Creature, tile, r.Aggressive); rv != enums.RET_NOERROR {
		return refuse(rv)
	}
	target := tile.topVisibleCreature(&p.Creature)
	if r.BlockingCreature && target != nil {
		return refuse(enums.RET_NOTENOUGHROOM)
	}
	if r.BlockingSolid && tile.hasProperty(BLOCKSOLID) {
		return refuse(enums.RET_NOTENOUGHROOM)
	}
	if !r.NeedTarget {
		if !r.Aggressive || p.Skull() != enums.SKULL_BLACK {
			return true
		}
		return refuse(enums.RET_YOUMAYNOTCASTAREAONBLACKSKULL)
	}
	if target == nil {
		return refuse(enums.RET_CANONLYUSETHISRUNEONCREATURES)
	}
	return g.checkAttackOnPlayer(p, r, target, refuse)
}

func (g *Game) checkAttackOnPlayer(p *Player, r SpellRules, target *Creature, refuse func(enums.ReturnValue) bool) bool {
	tp := target.player
	if !r.Aggressive || tp == nil || inPvPZone(&p.Creature, target) || p.SkullType(target) != enums.SKULL_NONE {
		return true
	}
	if p.secure == SECUREMODE_ON {
		return refuse(enums.RET_TURNSECUREMODETOATTACKUNMARKEDPLAYERS)
	}
	if p.Skull() == enums.SKULL_BLACK {
		return refuse(enums.RET_YOUMAYNOTATTACKTHISPLAYER)
	}
	return true
}

func (g *Game) canThrowSpell(from, target *Creature, r SpellRules) bool {
	fp, tp := from.Position(), target.Position()
	if fp.Z != tp.Z {
		return false
	}
	if r.Range == -1 {
		return g.canThrowObjectTo(fp, tp, r.BlockWalls, maxClientRangeX, maxClientRangeY)
	}
	return g.canThrowObjectTo(fp, tp, r.BlockWalls, r.Range, r.Range)
}

// CheckTargetSpell resolves and validates the creature targeted by a spell.
func (g *Game) CheckTargetSpell(pid uint32, r SpellRules) (targetID uint32, ok bool) {
	return g.CheckInstantTarget(pid, r, "", false, false)
}

// CheckInstantTarget resolves the attacked creature or the name parameter. A zero ID with ok
// tells the caller to cast in the player's facing direction.
func (g *Game) CheckInstantTarget(pid uint32, r SpellRules, param string, hasParam, allowDirection bool) (uint32, bool) {
	g.assertOnQueue("CheckInstantTarget")
	p := g.livePlayer(pid)
	if p == nil {
		return 0, false
	}
	refuse := func(rv enums.ReturnValue) bool {
		p.SendCancelMessage(rv)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	target := p.attacked
	missing := enums.RET_YOUCANONLYUSEITONCREATURES
	if hasParam {
		var named *Player
		named, missing = g.PlayerByNameWildcard(param)
		target = nil
		if named != nil {
			target = &named.Creature
		}
	}
	if r.LimitRange != 0 && target != nil &&
		!position.AreInRange(position.New(uint16(r.LimitRange), uint16(r.LimitRange), 0), target.Position(), p.Position()) {
		target = nil
	}
	if !allowDirection && (target == nil || target.health <= 0) {
		return 0, refuse(missing)
	}
	if target == nil {
		return 0, true
	}
	canSee := p.CanSeeCreature(target)
	if !canSee || !g.canThrowSpell(&p.Creature, target, r) {
		if canSee {
			return 0, refuse(enums.RET_CREATUREISNOTREACHABLE)
		}
		return 0, refuse(enums.RET_PLAYERWITHTHISNAMEISNOTONLINE)
	}
	if !g.checkInstantSpellCreature(p, r, target, refuse) {
		return 0, false
	}
	return target.id, true
}

func (g *Game) checkInstantSpellCreature(p *Player, r SpellRules, target *Creature, refuse func(enums.ReturnValue) bool) bool {
	if !g.checkSpell(p, r) {
		return false
	}
	to := target.Position()
	switch pz := p.Position().Z; {
	case pz > to.Z:
		return refuse(enums.RET_FIRSTGOUPSTAIRS)
	case pz < to.Z:
		return refuse(enums.RET_FIRSTGODOWNSTAIRS)
	}
	tile := g.tileOrCreate(to)
	if rv := g.canDoCombatTile(&p.Creature, tile, r.Aggressive); rv != enums.RET_NOERROR {
		return refuse(rv)
	}
	if r.BlockingCreature && target != nil {
		return refuse(enums.RET_NOTENOUGHROOM)
	}
	if r.BlockingSolid && tile.hasProperty(BLOCKSOLID) {
		return refuse(enums.RET_NOTENOUGHROOM)
	}
	if !r.NeedTarget {
		if !r.Aggressive || p.Skull() != enums.SKULL_BLACK {
			return true
		}
		return refuse(enums.RET_YOUMAYNOTCASTAREAONBLACKSKULL)
	}
	return g.checkAttackOnPlayer(p, r, target, refuse)
}

// ConjureSpec describes the items and costs involved in a conjuration.
type ConjureSpec struct {
	ID        uint16
	ReagentID uint32
	Count     int32
}

func (g *Game) internalConjureItem(p *Player, c ConjureSpec, transform bool, slot Slot, test bool) enums.ReturnValue {
	if !transform {
		it := g.CreateItem(c.ID, uint16(c.Count))
		if it == nil {
			return enums.RET_NOTPOSSIBLE
		}
		rv, _ := g.AddPlayerItem(p, it, true, SLOT_WHEREEVER)
		return rv
	}
	if c.ReagentID == 0 {
		return enums.RET_NOTPOSSIBLE
	}
	item := p.inventory[slot]
	if item != nil && uint32(item.ID) == c.ReagentID {
		if item.IsStackable() && item.ItemCount() != 1 {
			return enums.RET_YOUNEEDTOSPLITYOURSPEARS
		}
		if test {
			return enums.RET_NOERROR
		}
		ni := g.transformItem(item, c.ID, c.Count)
		if ni == nil {
			return enums.RET_NOTPOSSIBLE
		}
		g.StartDecay(ni)
		return enums.RET_NOERROR
	}
	return enums.RET_YOUNEEDAMAGICITEMTOCASTSPELL
}

// The Lua spell speaks only if conjuring succeeds.
func (g *Game) ConjureItem(pid uint32, r SpellRules, c ConjureSpec) bool {
	g.assertOnQueue("ConjureItem")
	p := g.livePlayer(pid)
	if p == nil || !g.checkSpell(p, r) {
		return false
	}
	if !p.HasFlag(enums.PlayerFlag_IgnoreSpellCheck) && p.combatZone() == TILESTATE_HARDCOREZONE {
		p.SendCancelMessage(enums.RET_CANNOTCONJUREITEMHERE)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	result := enums.RET_NOERROR
	if c.ReagentID != 0 {
		resLeft := g.internalConjureItem(p, c, true, SLOT_LEFT, true)
		if resLeft == enums.RET_NOERROR {
			resLeft = g.internalConjureItem(p, c, true, SLOT_LEFT, false)
			if resLeft == enums.RET_NOERROR {
				g.postSpell(p, r, false, true)
			}
		}
		resRight := g.internalConjureItem(p, c, true, SLOT_RIGHT, true)
		if resRight == enums.RET_NOERROR && (resLeft != enums.RET_NOERROR || g.checkSpell(p, r)) {
			resRight = g.internalConjureItem(p, c, true, SLOT_RIGHT, false)
			if resRight == enums.RET_NOERROR {
				g.postSpell(p, r, false, true)
			}
		}
		if resLeft == enums.RET_NOERROR || resRight == enums.RET_NOERROR {
			g.postSpell(p, r, true, false)
			g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_RED))
			return true
		}
		result = resLeft
		if (result == enums.RET_NOERROR && resRight != enums.RET_NOERROR) ||
			(result == enums.RET_YOUNEEDAMAGICITEMTOCASTSPELL && resRight == enums.RET_YOUNEEDTOSPLITYOURSPEARS) {
			result = resRight
		}
	} else if g.internalConjureItem(p, c, false, SLOT_WHEREEVER, false) == enums.RET_NOERROR {
		g.postSpell(p, r, true, true)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_RED))
		return true
	}
	if result != enums.RET_NOERROR {
		p.SendCancelMessage(result)
	}
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
	return false
}
