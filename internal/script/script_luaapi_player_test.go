// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (h onlinePlayersHost) OnlinePlayers() []Player { return slices.Clone(h.players) }

func (h *partnerShieldHost) WorldTime() int32 { return h.minutes }

func (h *partnerShieldHost) SetPlayerPartner(p Player, guid uint32) {
	h.partners = append(h.partners, partnerCall{p.ID(), guid})
}

func (h *partnerShieldHost) CreatureShield(c Creature) enums.PartyShields {
	return h.shields[c.ID()]
}

func (h *partnerShieldHost) CreaturePartyShield(observer, target Creature) enums.PartyShields {
	h.pairs = append(h.pairs, [2]uint32{observer.ID(), target.ID()})
	if observer.AsPlayer() != nil && target.AsPlayer() != nil {
		return enums.SHIELD_BLUE
	}
	return h.CreatureShield(target)
}

func (h *partnerShieldHost) SetCreaturePartyShield(c Creature, shield enums.PartyShields) {
	h.shields[c.ID()] = shield
	h.icons = append(h.icons, partyIconCall{"shield", c.ID(), uint32(shield)})
}

func (h *partnerShieldHost) SetCreatureSkullType(c Creature, skull enums.Skulls) {
	h.icons = append(h.icons, partyIconCall{"skull", c.ID(), uint32(skull)})
}

func (*fakeUnit) SendTutorial(uint8) {}

func (*fakeUnit) SendMapMarker(position.Position, uint8, string) {}

func (*fakeUnit) SendExtendedOpcode(uint8, string) {}

func (p *clientPlayer) SendTutorial(id uint8) {
	p.outputs = append(p.outputs, clientOutput{kind: "tutorial", value: id})
}

func (p *clientPlayer) SendMapMarker(pos position.Position, mark uint8, description string) {
	p.outputs = append(p.outputs, clientOutput{kind: "marker", value: mark, pos: pos, text: description})
}

func (p *clientPlayer) SendExtendedOpcode(opcode uint8, buffer string) {
	p.outputs = append(p.outputs, clientOutput{kind: "extended", value: opcode, text: buffer})
}

func clientLuaFixture(t *testing.T, player *clientPlayer, host *fakeHost) (func(string), *bytes.Buffer) {
	t.Helper()
	d, log := realDeps(t)
	setTestPorts(d, &clientHost{fakeHost: host, player: player})
	NewScriptRuntime(d)
	in := d.newInterface("Player client API")
	in.InitState()
	t.Cleanup(func() { in.CloseState() })
	log.Reset()
	return func(code string) {
		t.Helper()
		if !in.LoadBuffer("local cid = 0x10000001\n" + code) {
			t.Fatalf("Lua: %s\n%s", code, log)
		}
	}, log
}

func (*fakeUnit) HasClient() bool { return false }

func (p *clientPlayer) AsPlayer() Player { return p }

func (p *clientPlayer) HasClient() bool { return p.connected }

func (p *clientPlayer) OperatingSystem() enums.OperatingSystem { return p.os }

func (h *clientHost) CreatureByID(id uint32) Creature {
	if id == h.player.ID() {
		return h.player
	}
	return h.fakeHost.CreatureByID(id)
}

func (u *fakeUnit) FreeCapacity() float64 { return u.freeCap }

func (u *fakeUnit) CreatureLight() enums.LightInfo { return u.light }

func (u *fakeUnit) Weapon(ignoreAmmo bool) *world.Item {
	u.weaponIgnoreAmmo = append(u.weaponIgnoreAmmo, ignoreAmmo)
	if ignoreAmmo {
		return u.weapon
	}
	return nil
}

func (u *fakeUnit) NameDescription() string { return u.nameDesc }

func (u *fakeUnit) AppendNameDescription(v string) { u.nameDesc += v }

func (u *fakeUnit) SpecialDescription() string { return u.special }

func (u *fakeUnit) SetSpecialDescription(v string) { u.special = v }

func (u *fakeUnit) LossPercent(kind int) uint32 { return u.loss[enums.LossTypes(kind)] }

func (u *fakeUnit) SetLossSkill(v bool) { u.lossSkill = v }

func (u *fakeUnit) LossSkill() bool { return u.lossSkill }

func (u *fakeUnit) SwitchSaving() { u.saving = !u.saving }

func (u *fakeUnit) IsSaving() bool { return u.saving }

func (u *fakeUnit) LastLoad() int64 { return u.lastLoad }

func (u *fakeUnit) Rates() [enums.SKILL__LAST + 1]float64 { return u.rates }

func (u *fakeUnit) LearnInstantSpell(name string) {
	if !u.LearnedSpell(name) {
		u.learnedInstant = append(u.learnedInstant, name)
	}
}

func (u *fakeUnit) LearnedSpell(name string) bool {
	return slices.ContainsFunc(u.learnedInstant, func(learned string) bool { return strings.EqualFold(learned, name) })
}

func (u *fakeUnit) UnlearnInstantSpell(name string) {
	u.unlearnedInstant = append(u.unlearnedInstant, name)
	if i := slices.Index(u.learnedInstant, name); i >= 0 {
		u.learnedInstant = slices.Delete(u.learnedInstant, i, i+1)
	}
}

func (u *fakeUnit) RemoveOutfitByLookType(id, addons uint32) bool {
	u.outfitRemovals = append(u.outfitRemovals, outfitRemoval{true, id, addons})
	return id == 128
}

func (u *fakeUnit) RemoveOutfit(id, addons uint32) bool {
	u.outfitRemovals = append(u.outfitRemovals, outfitRemoval{false, id, addons})
	return id == 1
}

func (u *fakeUnit) SetCapacity(v float64) { u.capacities = append(u.capacities, v) }

func (u *fakeUnit) SetMagicLevel(v uint64) { u.magicLevels = append(u.magicLevels, v) }

func (u *fakeUnit) SetSkillLevel(skill enums.Skills, value uint32) bool {
	u.skillLevels = append(u.skillLevels, skillLevel{skill, value})
	return true
}

func (h *partyCastHost) PartyLeader(p Player) Player { return h.leaders[p.ID()] }

func (h *partyCastHost) PlayerJoinParty(pid, leaderID uint32) {
	h.joins = append(h.joins, [2]uint32{pid, leaderID})
}

func (h *partyCastHost) PlayerLeaveParty(pid uint32, forced bool) {
	h.leaves = append(h.leaves, partyLeaveCall{pid, forced})
}

func (h *partyCastHost) CastingPlayers() []Player { return h.casts }

type luaPathCall struct {
	cid         uint32
	to          position.Position
	maxDistance int32
}

type luaSightCall struct {
	from, to   position.Position
	floorCheck bool
}

func (h *playerPathHost) SetPlayerPzLocked(p Player, locked bool) {
	h.locks = append(h.locks, locked)
	h.units[p.ID()].pzLocked = locked
}

func (h *playerPathHost) PlayerTradeState(Player) uint8 { return h.tradeState }

func (h *playerPathHost) PlayerModes(Player) (world.ChaseMode, world.FightMode, world.SecureMode) {
	return world.CHASEMODE_FOLLOW, world.FIGHTMODE_DEFENSE, world.SECUREMODE_OFF
}

func (h *playerPathHost) PlayerPartner(Player) uint32 { return h.partner }

func (h *playerPathHost) ExperienceStageList() ([]world.ExperienceStageEntry, bool) {
	return h.stages, h.stagesOn
}

func (h *playerPathHost) CreaturePathTo(c Creature, to position.Position, maxDistance int32) ([]position.Direction, bool) {
	h.paths = append(h.paths, luaPathCall{c.ID(), to, maxDistance})
	switch maxDistance {
	case -1:
		return []position.Direction{position.NORTHEAST, position.NORTH, position.WEST}, true
	case 0:
		return nil, true
	default:
		return nil, false
	}
}

func (h *playerPathHost) IsSightClear(from, to position.Position, floorCheck bool) bool {
	h.sight = append(h.sight, luaSightCall{from, to, floorCheck})
	return !floorCheck
}

func (h *playerPathHost) PlayerFollowCreature(playerID, targetID uint32) bool {
	h.followCalls = append(h.followCalls, [2]uint32{playerID, targetID})
	return h.followOK
}

type progress31 struct {
	manaAdvances   []manaAdvance
	skillAdvances  []skillAdvance
	expChanges     []int64
	soulPlayer     world.Player
	staminaMinutes uint32
	rate           float32
	party          []*world.Player
}

type manaAdvance struct {
	points     uint32
	multiplier bool
}

type skillAdvance struct {
	skill, tries uint32
	multiplier   bool
}

type calls31 struct {
	removePersistent []bool
	outfitDuration   int32
	healthChanges    []healthChange
	manaChanges      []manaChange
	directCombat     []directCombatCall
	instantTarget    instantTargetCall
	nativeParam      string
	chameleonPos     position.Position
	refuseNative     bool
}

type healthChange struct {
	c      Creature
	change int32
	effect enums.MagicEffect
	color  enums.Color
	force  bool
}

type manaChange struct {
	c          Creature
	change     int32
	aggressive bool
}

func (h *fakeHost) CreatureAddHealth(c Creature, change int32, effect enums.MagicEffect, color enums.Color, force bool) {
	h.healthChanges = append(h.healthChanges, healthChange{c, change, effect, color, force})
}

func (h *fakeHost) CreatureAddMana(c Creature, change int32, aggressive bool) {
	h.manaChanges = append(h.manaChanges, manaChange{c, change, aggressive})
}

func (u *fakeUnit) Experience() uint64 { return 1<<63 + 4096 }

func (u *fakeUnit) Soul() int32 { return max(0, u.soulPlayer.Soul()+u.soulBonus) }

func (u *fakeUnit) BaseSoul() int32 { return u.soulPlayer.BaseSoul() }

func (u *fakeUnit) ChangeSoul(change int32) { u.soulPlayer.ChangeSoul(change) }

func (u *fakeUnit) SpentMana() uint64 { return 1<<32 + 123 }

func (u *fakeUnit) StaminaMinutes() uint32 { return u.staminaMinutes }

func (u *fakeUnit) SetStaminaMinutes(minutes uint32) { u.staminaMinutes = minutes }

func (u *fakeUnit) SkillTries(skill uint32) (uint32, bool) {
	return 1<<31 + 5, skill == uint32(enums.SKILL_SWORD)
}

func (u *fakeUnit) RequiredMana(level uint32) uint64 {
	return 1<<32 + uint64(level)
}

func (u *fakeUnit) RequiredSkillTries(skill, level int32) uint32 {
	if skill == -1 && level == -2 {
		return 123
	}
	return 0
}

func (u *fakeUnit) AddSpentMana(points uint32, multiplier bool) {
	u.manaAdvances = append(u.manaAdvances, manaAdvance{points, multiplier})
}

func (u *fakeUnit) AddSkillTry(skill, tries uint32, multiplier bool) {
	u.skillAdvances = append(u.skillAdvances, skillAdvance{skill, tries, multiplier})
}

func (u *fakeUnit) AddExperienceFromScript(amount int64) bool {
	u.expChanges = append(u.expChanges, amount)
	return amount != 0
}

func (u *fakeUnit) SetRate(skill uint32, rate float32) bool {
	if skill != uint32(enums.SKILL__LAST) {
		return false
	}
	u.rate = rate
	return true
}

const ghostCID = "0x10000099"

func (w *testWorld) wantLog(t *testing.T, parts ...string) {
	t.Helper()
	got := w.log.String()
	for _, p := range parts {
		if !strings.Contains(got, p) {
			t.Errorf("log missing %q:\n%s", p, got)
		}
	}
}

func enumNum(rv enums.ReturnValue) string { return itoaClass(enums.MessageClasses(rv)) }
