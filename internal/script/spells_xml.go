// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

var reservedSpellNames = []string{
	"melee", "physical", "poison", "earth", "fire", "ice", "freeze", "energy", "drown", "death", "curse", "holy",
	"lifedrain", "manadrain", "healing", "speed", "outfit", "invisible", "drunk", "firefield", "poisonfield",
	"energyfield", "firecondition", "poisoncondition", "energycondition", "drowncondition", "freezecondition",
	"cursecondition",
}

// Spell holds the requirements and targeting rules common to instant and rune spells.
type Spell struct {
	name             string
	level            int32
	magLevel         int32
	mana             int32
	manaPercent      int32
	soul             int32
	rng              int32
	exhaustion       uint32
	needTarget       bool
	needWeapon       bool
	selfTarget       bool
	blockingSolid    bool
	blockingCreature bool
	enabled          bool
	premium          bool
	isAggressive     bool
	learnable        bool
	vocSpellMap      map[int32]bool
	vocStringVec     []string
}

func newSpell() Spell {
	return Spell{rng: -1, exhaustion: 1000, enabled: true, isAggressive: true, vocSpellMap: map[int32]bool{}}
}

// Name returns the spell's configured name.
func (s *Spell) Name() string { return s.name }

// Level returns the minimum character level required to cast the spell.
func (s *Spell) Level() int32 { return s.level }

// MagicLevel returns the minimum magic level required to cast the spell.
func (s *Spell) MagicLevel() int32 { return s.magLevel }

// Mana returns the spell's fixed mana cost.
func (s *Spell) Mana() int32 { return s.mana }

// ManaPercent returns the spell's mana cost as a percentage of maximum mana.
func (s *Spell) ManaPercent() int32 { return s.manaPercent }

// Soul returns the soul cost of casting the spell.
func (s *Spell) Soul() int32 { return s.soul }

// Range returns the spell's configured casting range.
func (s *Spell) Range() int32 { return s.rng }

// Exhaustion returns the spell's configured exhaustion duration.
func (s *Spell) Exhaustion() uint32 { return s.exhaustion }

// NeedTarget reports whether the spell requires a target.
func (s *Spell) NeedTarget() bool { return s.needTarget }

// NeedWeapon reports whether casting the spell requires a weapon.
func (s *Spell) NeedWeapon() bool { return s.needWeapon }

// SelfTarget reports whether the spell targets its caster.
func (s *Spell) SelfTarget() bool { return s.selfTarget }

// BlockingSolid reports whether a solid tile blocks the spell.
func (s *Spell) BlockingSolid() bool { return s.blockingSolid }

// BlockingCreature reports whether a creature occupying the tile blocks the spell.
func (s *Spell) BlockingCreature() bool { return s.blockingCreature }

// IsEnabled reports whether the spell is enabled.
func (s *Spell) IsEnabled() bool { return s.enabled }

// IsPremium reports whether casting the spell requires premium status.
func (s *Spell) IsPremium() bool { return s.premium }

// IsAggressive reports whether the spell is considered aggressive.
func (s *Spell) IsAggressive() bool { return s.isAggressive }

// IsLearnable reports whether the character must learn the spell before casting it.
func (s *Spell) IsLearnable() bool { return s.learnable }

// VocationMap returns the vocation IDs that meet the spell's requirements.
func (s *Spell) VocationMap() map[int32]bool { return s.vocSpellMap }

func (s *Spell) configureSpell(d *Deps, p *tools.XMLNode) bool {
	name, ok := p.ReadString("name")
	if !ok {
		d.log("Error: [Spell::configureSpell] Spell without name.\n")
		return false
	}
	s.name = name
	for _, r := range reservedSpellNames {
		if tools.AsLowerCaseString(name) == r {
			d.log("Error: [Spell::configureSpell] Spell is using a reserved name: " + r + "\n")
			return false
		}
	}

	if v, ok := p.ReadInteger("lvl"); ok {
		s.level = v
	} else if v, ok := p.ReadInteger("level"); ok {
		s.level = v
	}
	if v, ok := p.ReadInteger("maglv"); ok {
		s.magLevel = v
	} else if v, ok := p.ReadInteger("magiclevel"); ok {
		s.magLevel = v
	}
	if v, ok := p.ReadInteger("mana"); ok {
		s.mana = v
	}
	if v, ok := p.ReadInteger("manapercent"); ok {
		s.manaPercent = v
	}
	if v, ok := p.ReadInteger("soul"); ok {
		s.soul = v
	}
	if v, ok := p.ReadInteger("exhaustion"); ok {
		s.exhaustion = uint32(v)
	}
	if v, ok := p.ReadString("enabled"); ok {
		s.enabled = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("prem"); ok {
		s.premium = tools.BooleanString(v)
	} else if v, ok := p.ReadString("premium"); ok {
		s.premium = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("needtarget"); ok {
		s.needTarget = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("needweapon"); ok {
		s.needWeapon = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("selftarget"); ok {
		s.selfTarget = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("needlearn"); ok {
		s.learnable = tools.BooleanString(v)
	}
	if v, ok := p.ReadInteger("range"); ok {
		s.rng = v
	}
	if v, ok := p.ReadString("blocking"); ok {
		s.blockingCreature = tools.BooleanString(v)
		s.blockingSolid = s.blockingCreature
	}
	if v, ok := p.ReadString("blocktype"); ok {
		switch tools.AsLowerCaseString(v) {
		case "all":
			s.blockingCreature, s.blockingSolid = true, true
		case "solid":
			s.blockingSolid = true
		case "creature":
			s.blockingCreature = true
		default:
			d.log("[Warning - Spell::configureSpell] Blocktype \"" + v + "\" does not exist.\n")
		}
	}
	if v, ok := p.ReadString("aggressive"); ok {
		s.isAggressive = tools.BooleanString(v)
	}

	d.parseVocations(p, s.vocSpellMap, &s.vocStringVec, "[Warning - Spell::configureSpell] ")
	return true
}

// InstantSpell describes a spell invoked by an incantation.
type InstantSpell struct {
	TalkAction
	Spell
	needDirection           bool
	hasParam                bool
	checkLineOfSight        bool
	casterTargetOrDirection bool
	limitRange              int32
	function                string
	conjure                 *ConjureSpell
}

func newInstantSpell(d *Deps, iface *luavm.Interface) *InstantSpell {
	return &InstantSpell{TalkAction: *newTalkAction(d, iface), Spell: newSpell(), checkLineOfSight: true}
}

// NeedDirection reports whether the spell is cast in the caster's facing direction.
func (i *InstantSpell) NeedDirection() bool { return i.needDirection }

// HasParam reports whether the incantation accepts a parameter.
func (i *InstantSpell) HasParam() bool { return i.hasParam }

// CheckLineOfSight reports whether casting requires a clear path to the target.
func (i *InstantSpell) CheckLineOfSight() bool { return i.checkLineOfSight }

// CasterTargetOrDirection reports whether the spell falls back to the facing direction when there is no target.
func (i *InstantSpell) CasterTargetOrDirection() bool { return i.casterTargetOrDirection }

// LimitRange returns the additional range limit for the instant spell.
func (i *InstantSpell) LimitRange() int32 { return i.limitRange }

// Function returns the name of the configured native spell handler.
func (i *InstantSpell) Function() string { return i.function }

// Conjure returns the conjuration details if the spell creates items.
func (i *InstantSpell) Conjure() *ConjureSpell { return i.conjure }

func (i *InstantSpell) scriptEventName() string   { return "onCastSpell" }
func (i *InstantSpell) scriptEventParams() string { return "cid, var" }

func (i *InstantSpell) configureEvent(p *tools.XMLNode) bool {
	if !i.Spell.configureSpell(i.deps, p) {
		return false
	}
	if !i.TalkAction.configureEvent(p) {
		return false
	}
	if v, ok := p.ReadString("param"); ok {
		i.hasParam = tools.BooleanString(v)
	} else if v, ok := p.ReadString("params"); ok {
		i.hasParam = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("direction"); ok {
		i.needDirection = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("casterTargetOrDirection"); ok {
		i.casterTargetOrDirection = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("blockwalls"); ok {
		i.checkLineOfSight = tools.BooleanString(v)
	}
	if v, ok := p.ReadInteger("limitRange"); ok {
		i.limitRange = v
	}
	return true
}

func (i *InstantSpell) loadFunction(functionName string) bool {
	switch f := tools.AsLowerCaseString(functionName); f {
	case "summonmonster":
		i.function = f
	case "searchplayer", "levitate", "illusion":
		i.isAggressive = false
		i.function = f
	default:
		i.logf("[Warning - InstantSpell::loadFunction] Function \"" + functionName + "\" does not exist.\n")
		return false
	}
	i.scripted = eventScriptFalse
	return true
}

// ConjureSpell describes an instant spell that creates items.
type ConjureSpell struct {
	InstantSpell
	conjureID        uint32
	conjureCount     uint32
	conjureReagentID uint32
}

func newConjureSpell(d *Deps, iface *luavm.Interface) *ConjureSpell {
	c := &ConjureSpell{InstantSpell: *newInstantSpell(d, iface), conjureCount: 1}
	c.isAggressive = false
	c.conjure = c
	return c
}

// ConjureID returns the item ID produced by the conjuration.
func (c *ConjureSpell) ConjureID() uint32 { return c.conjureID }

// ConjureCount returns the number of items or charges produced.
func (c *ConjureSpell) ConjureCount() uint32 { return c.conjureCount }

// ConjureReagentID returns the item ID consumed by the conjuration, or zero when no reagent is required.
func (c *ConjureSpell) ConjureReagentID() uint32 { return c.conjureReagentID }

func (c *ConjureSpell) configureEvent(p *tools.XMLNode) bool {
	if !c.InstantSpell.configureEvent(p) {
		return false
	}
	if v, ok := p.ReadInteger("conjureId"); ok {
		c.conjureID = uint32(v)
	}
	if v, ok := p.ReadInteger("conjureCount"); ok {
		c.conjureCount = uint32(v)
	} else if c.conjureID != 0 {
		if c.deps.Items != nil {
			if t := c.deps.Items.Get(int32(c.conjureID)); t != nil && t.Charges != 0 {
				c.conjureCount = t.Charges
			}
		}
	}
	if v, ok := p.ReadInteger("reagentId"); ok {
		c.conjureReagentID = uint32(v)
	}
	return true
}

func (c *ConjureSpell) loadFunction(functionName string) bool {
	switch f := tools.AsLowerCaseString(functionName); f {
	case "conjureitem", "conjurerune":
		c.function = "conjureitem"
	default:
		c.logf("[Warning - ConjureSpell::loadFunction] Function \"" + functionName + "\" does not exist.\n")
		return false
	}
	c.scripted = eventScriptFalse
	return true
}

// RuneSpell describes a spell invoked by using a rune item.
type RuneSpell struct {
	Action
	Spell
	hasCharges   bool
	runeID       uint32
	runeFunction string
}

func newRuneSpell(d *Deps, iface *luavm.Interface) *RuneSpell {
	r := &RuneSpell{Action: *newAction(d, iface), Spell: newSpell(), hasCharges: true}
	r.allowFarUse = true
	return r
}

// RuneItemID returns the item ID of the rune.
func (r *RuneSpell) RuneItemID() uint32 { return r.runeID }

// HasCharges reports whether the rune is configured with charges.
func (r *RuneSpell) HasCharges() bool { return r.hasCharges }

// RuneFunction returns the name of the configured native rune spell handler.
func (r *RuneSpell) RuneFunction() string { return r.runeFunction }

func (r *RuneSpell) scriptEventName() string   { return "onCastSpell" }
func (r *RuneSpell) scriptEventParams() string { return "cid, var" }

func (r *RuneSpell) configureEvent(p *tools.XMLNode) bool {
	if !r.Spell.configureSpell(r.deps, p) {
		return false
	}
	if !r.Action.configureEvent(p) {
		return false
	}
	v, ok := p.ReadInteger("id")
	if !ok {
		r.logf("Error: [RuneSpell::configureSpell] Rune spell without id.\n")
		return false
	}
	r.runeID = uint32(v)
	if s, ok := p.ReadString("charges"); ok {
		r.hasCharges = tools.BooleanString(s)
	}

	if t := r.deps.itemType(int32(r.runeID)); t != nil {
		if r.level != 0 && r.level != t.RuneLevel {
			t.RuneLevel = r.level
		}
		if r.magLevel != 0 && r.magLevel != t.RuneMagLevel {
			t.RuneMagLevel = r.magLevel
		}
		t.VocationString = parseVocationString(r.vocStringVec)
	}
	return true
}

func (r *RuneSpell) loadFunction(functionName string) bool {
	switch f := tools.AsLowerCaseString(functionName); f {
	case "chameleon":
		r.runeFunction = "illusion"
	case "convince":
		r.runeFunction = "convince"
	default:
		r.logf("[Warning - RuneSpell::loadFunction] Function \"" + functionName + "\" does not exist.\n")
		return false
	}
	r.scripted = eventScriptFalse
	return true
}

func (s *Spells) scriptBaseName() string { return "spells" }

func (s *Spells) clear() {
	s.runes, s.instants, s.instantOrder = map[uint32]*RuneSpell{}, map[string]*InstantSpell{}, nil
	clear(s.monsterScripts)
	s.iface.ReInitState()
}

func (s *Spells) getInterface() *luavm.Interface { return s.iface }

func (s *Spells) getEvent(nodeName string) event {
	switch tools.AsLowerCaseString(nodeName) {
	case "rune":
		return newRuneSpell(s.deps, s.iface)
	case "instant":
		return newInstantSpell(s.deps, s.iface)
	case "conjure":
		return newConjureSpell(s.deps, s.iface)
	}
	return nil
}

func (s *Spells) registerEvent(ev event, _ *tools.XMLNode, override bool) bool {
	var instant *InstantSpell
	switch e := ev.(type) {
	case *ConjureSpell:
		instant = &e.InstantSpell
	case *InstantSpell:
		instant = e
	case *RuneSpell:
		if _, dup := s.runes[e.runeID]; !dup || override {
			bindEvent(s.runes, e.runeID, e)
			return true
		}
		s.deps.log("[Warning - Spells::registerEvent] Duplicate registered rune with id: " + strconv.FormatUint(uint64(e.runeID), 10) + "\n")
		return false
	default:
		return false
	}

	if _, dup := s.instants[instant.words]; !dup || override {
		bindEvent(s.instants, instant.words, instant)
		s.instantOrder = nil
		return true
	}
	s.deps.log("[Warning - Spells::registerEvent] Duplicate registered instant spell with words: " + instant.words + "\n")
	return false
}
