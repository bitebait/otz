// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"maps"
	"strconv"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// WeaponKind classifies weapon registrations as melee, distance, or wand.
type WeaponKind int

const (
	WeaponKindMelee WeaponKind = iota
	WeaponKindDistance
	WeaponKindWand
)

// Weapon describes the requirements, damage, and handler for a registered weapon.
type Weapon struct {
	Event
	Kind WeaponKind

	id              uint16
	level           int32
	magLevel        int32
	mana            int32
	manaPercent     int32
	soul            int32
	exhaustion      uint32
	premium         bool
	enabled         bool
	wieldUnproperly bool
	swing           bool
	ammoAction      enums.AmmoAction
	vocWeaponMap    map[int32]bool

	combatType      enums.CombatType
	blockedByArmor  bool
	blockedByShield bool
	distanceEffect  enums.ShootEffect

	elementType                                           enums.CombatType
	elementDamage                                         int32
	hitChance, maxHitChance, breakChance, ammoAttackValue int32
	minChange, maxChange                                  int32

	function string
}

func newWeapon(d *Deps, iface *luavm.Interface, kind WeaponKind) *Weapon {
	w := &Weapon{
		Event: newEvent(d, iface), Kind: kind,
		enabled: true, swing: true, ammoAction: enums.AMMOACTION_NONE,
		combatType: enums.COMBAT_PHYSICALDAMAGE, blockedByArmor: true, blockedByShield: true,
		distanceEffect: enums.SHOOT_EFFECT_NONE, vocWeaponMap: map[int32]bool{},
	}
	switch kind {
	case WeaponKindMelee:
		w.elementType = enums.COMBAT_NONE
	case WeaponKindDistance:
		w.hitChance = -1
		w.swing, w.blockedByShield = false, false
	case WeaponKindWand:
		w.blockedByArmor, w.blockedByShield = false, false
	}
	return w
}

// ID returns the item ID associated with the weapon.
func (w *Weapon) ID() uint32 { return uint32(w.id) }

// ReqLevel returns the minimum character level for wielding the weapon.
func (w *Weapon) ReqLevel() uint32 { return uint32(w.level) }

// ReqMagLv returns the minimum magic level for wielding the weapon.
func (w *Weapon) ReqMagLv() uint32 { return uint32(w.magLevel) }

// Mana returns the fixed mana cost of attacking with the weapon.
func (w *Weapon) Mana() int32 { return w.mana }

// ManaPercent returns the weapon's mana cost as a percentage of maximum mana.
func (w *Weapon) ManaPercent() int32 { return w.manaPercent }

// Soul returns the soul cost of attacking with the weapon.
func (w *Weapon) Soul() int32 { return w.soul }

// Exhaustion returns the configured exhaustion duration for the weapon.
func (w *Weapon) Exhaustion() uint32 { return w.exhaustion }

// IsPremium reports whether the weapon requires premium status.
func (w *Weapon) IsPremium() bool { return w.premium }

// IsEnabled reports whether the weapon registration is enabled.
func (w *Weapon) IsEnabled() bool { return w.enabled }

// IsWieldedUnproperly reports whether wielding the weapon without meeting its requirements is allowed.
func (w *Weapon) IsWieldedUnproperly() bool { return w.wieldUnproperly }

// Swing reports whether the weapon is configured to swing.
func (w *Weapon) Swing() bool { return w.swing }

// VocationMap returns the vocation IDs that meet the weapon's requirements.
func (w *Weapon) VocationMap() map[int32]bool { return w.vocWeaponMap }

// CombatType returns the weapon's primary combat damage type.
func (w *Weapon) CombatType() enums.CombatType { return w.combatType }

// ElementType returns the weapon's additional elemental damage type.
func (w *Weapon) ElementType() enums.CombatType { return w.elementType }

// ElementDamage returns the weapon's additional elemental damage.
func (w *Weapon) ElementDamage() int32 { return w.elementDamage }

// HitChance returns the configured hit, maximum hit, and break chances.
func (w *Weapon) HitChance() (hit, max, brk int32) {
	return w.hitChance, w.maxHitChance, w.breakChance
}

// WandRange returns the minimum and maximum wand damage.
func (w *Weapon) WandRange() (min, max int32) { return w.minChange, w.maxChange }

// Function returns the name of the configured native weapon handler.
func (w *Weapon) Function() string { return w.function }

func (w *Weapon) spec() *world.WeaponSpec {
	params := world.NewCombatParams()
	params.Type = w.combatType
	params.BlockedByArmor, params.BlockedByShield = w.blockedByArmor, w.blockedByShield
	params.Distance = uint8(w.distanceEffect)
	kind := world.WeaponMelee
	switch w.Kind {
	case WeaponKindDistance:
		kind = world.WeaponDistance
	case WeaponKindWand:
		kind = world.WeaponWand
	}
	return &world.WeaponSpec{
		Kind: kind, ID: w.id, Scripted: w.IsScripted(),
		Level: w.level, MagLevel: w.magLevel, Mana: w.mana, ManaPercent: w.manaPercent, Soul: w.soul,
		Exhaustion: w.exhaustion, Premium: w.premium, Enabled: w.enabled, WieldUnproperly: w.wieldUnproperly,
		Swing: w.swing, AmmoAction: w.ammoAction, Vocations: maps.Clone(w.vocWeaponMap), Params: params,
		ElementType: w.elementType, ElementDamage: w.elementDamage,
		HitChance: w.hitChance, MaxHitChance: w.maxHitChance, BreakChance: w.breakChance, AmmoAttack: w.ammoAttackValue,
		MinChange: w.minChange, MaxChange: w.maxChange,
	}
}

func (w *Weapon) executeUseWeapon(p Player, v luaVariant) bool {
	return w.execVariant("Weapon::executeUseWeapon", p, v)
}

func (w *Weapon) scriptEventName() string   { return "onUseWeapon" }
func (w *Weapon) scriptEventParams() string { return "cid, var" }

func (w *Weapon) configureEvent(p *tools.XMLNode) bool {
	d := w.deps
	v, ok := p.ReadInteger("id")
	if !ok {
		d.log("Error: [Weapon::configureEvent] Weapon without id.\n")
		return false
	}
	w.id = uint16(v)

	var wieldInfo uint32
	if v, ok := firstInt(p, "lv", "lvl", "level"); ok {
		w.level = v
		if w.level > 0 {
			wieldInfo |= uint32(enums.WIELDINFO_LEVEL)
		}
	}
	if v, ok := firstInt(p, "maglv", "maglvl", "maglevel"); ok {
		w.magLevel = v
		if w.magLevel > 0 {
			wieldInfo |= uint32(enums.WIELDINFO_MAGLV)
		}
	}
	if v, ok := p.ReadInteger("mana"); ok {
		w.mana = v
	}
	if v, ok := p.ReadInteger("manapercent"); ok {
		w.manaPercent = v
	}
	if v, ok := p.ReadInteger("soul"); ok {
		w.soul = v
	}
	if v, ok := firstInt(p, "exhaust", "exhaustion"); ok {
		w.exhaustion = uint32(v)
	}
	if s, ok := firstStr(p, "prem", "premium"); ok {
		w.premium = tools.BooleanString(s)
		if w.premium {
			wieldInfo |= uint32(enums.WIELDINFO_PREMIUM)
		}
	}
	if s, ok := p.ReadString("enabled"); ok {
		w.enabled = tools.BooleanString(s)
	}
	if s, ok := p.ReadString("unproperly"); ok {
		w.wieldUnproperly = tools.BooleanString(s)
	}
	if s, ok := p.ReadString("swing"); ok {
		w.swing = tools.BooleanString(s)
	}
	if s, ok := p.ReadString("type"); ok {
		w.combatType = tools.GetCombatType(s)
	}

	var vocStrings []string
	d.parseVocations(p, w.vocWeaponMap, &vocStrings, "[Warning - Weapon::configureEvent] ")
	if len(w.vocWeaponMap) != 0 {
		wieldInfo |= uint32(enums.WIELDINFO_VOCREQ)
	}

	if wieldInfo != 0 {
		if t := d.itemType(int32(w.id)); t != nil {
			t.MinReqMagicLevel = uint32(w.magLevel)
			t.MinReqLevel = uint32(w.level)
			t.WieldInfo = wieldInfo
			t.VocationString = parseVocationString(vocStrings)
		}
	}

	if w.Kind == WeaponKindWand {
		if v, ok := p.ReadInteger("min"); ok {
			w.minChange = v
		}
		if v, ok := p.ReadInteger("max"); ok {
			w.maxChange = v
		}
	}
	return w.configureWeapon(w.id)
}

func (w *Weapon) configureWeapon(id uint16) bool {
	if it := w.deps.Items; it != nil {
		t := it.Get(int32(id))
		if t == nil {
			w.id = id
			return true
		}
		switch w.Kind {
		case WeaponKindMelee:
			w.elementType = t.Abilities.ElementType
			w.elementDamage = int32(t.Abilities.ElementDamage)
		case WeaponKindDistance:
			if t.AmmoType != enums.AMMO_NONE {
				w.maxHitChance = 90
			} else {
				w.maxHitChance = 75
			}
			if t.HitChance > 0 {
				w.hitChance = t.HitChance
			}
			if t.MaxHitChance > 0 {
				w.maxHitChance = t.MaxHitChance
			}
			if t.BreakChance > 0 {
				w.breakChance = t.BreakChance
			}
			if t.AmmoAction != enums.AMMOACTION_NONE {
				w.ammoAction = t.AmmoAction
			}
			w.distanceEffect = t.ShootType
			w.ammoAttackValue = t.Attack
		case WeaponKindWand:
			w.distanceEffect = t.ShootType
		}
		w.id = uint16(t.ID)
		return true
	}
	w.id = id
	return true
}

func (w *Weapon) loadFunction(functionName string) bool {
	switch f := tools.AsLowerCaseString(functionName); f {
	case "internalloadweapon", "default":
		w.scripted = eventScriptFalse
		w.function = f
		return w.configureWeapon(w.id)
	}
	return false
}

func firstInt(p *tools.XMLNode, names ...string) (int32, bool) {
	for _, n := range names {
		if v, ok := p.ReadInteger(n); ok {
			return v, true
		}
	}
	return 0, false
}

func firstStr(p *tools.XMLNode, names ...string) (string, bool) {
	for _, n := range names {
		if v, ok := p.ReadString(n); ok {
			return v, true
		}
	}
	return "", false
}

// Weapons registers weapon handlers and owns their Lua interface.
type Weapons struct {
	baseEvents
	iface *luavm.Interface

	weapons map[uint32]*Weapon
	// Invalidate exported weapon specs when registrations change.
	specs map[uint16]*world.WeaponSpec
}

// NewWeapons initializes the weapon registry and its Lua interface.
func NewWeapons(d *Deps) *Weapons {
	w := &Weapons{baseEvents: baseEvents{deps: d}, weapons: map[uint32]*Weapon{}}
	w.iface = d.newInterface("Weapon Interface")
	w.iface.InitState()
	return w
}

// LoadFromXml loads weapon registrations from their XML definitions.
func (w *Weapons) LoadFromXml() bool { return w.loadFromXml(w) }

// Reload reloads weapon definitions and scripts.
func (w *Weapons) Reload() bool { return w.reload(w) }

// ParseEventNode parses and registers a weapon from an XML node.
func (w *Weapons) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(w, p, scriptsPath, override)
}

// Interface returns the Lua interface used by weapon scripts.
func (w *Weapons) Interface() *luavm.Interface { return w.iface }

// Count returns the total weapon registrations and the counts by weapon kind.
func (w *Weapons) Count() (total, melee, distance, wand int) {
	for _, x := range w.weapons {
		switch x.Kind {
		case WeaponKindMelee:
			melee++
		case WeaponKindDistance:
			distance++
		case WeaponKindWand:
			wand++
		}
	}
	return len(w.weapons), melee, distance, wand
}

// GetWeapon returns the weapon registered for the given item ID.
func (w *Weapons) GetWeapon(id uint32) *Weapon { return w.weapons[id] }

// Spec returns the combat specification for the given weapon item ID.
func (w *Weapons) Spec(id uint16) *world.WeaponSpec {
	if spec := w.specs[id]; spec != nil {
		return spec
	}
	weapon := w.weapons[uint32(id)]
	if weapon == nil {
		return nil
	}
	if w.specs == nil {
		w.specs = map[uint16]*world.WeaponSpec{}
	}
	spec := weapon.spec()
	w.specs[id] = spec
	return spec
}

func (w *Weapons) onUseWeapon(p Player, id uint16, v luaVariant) {
	if weapon := w.weapons[uint32(id)]; weapon != nil && weapon.IsScripted() {
		weapon.executeUseWeapon(p, v)
	}
}

// LoadDefaults registers default weapons using the loaded item definitions.
func (w *Weapons) LoadDefaults() bool {
	items := w.deps.Items
	if items == nil {
		return true
	}
	for i := uint32(0); i <= uint32(items.Size()); i++ {
		it := items.Element(i)
		if it == nil {
			continue
		}
		if _, ok := w.weapons[uint32(it.ID)]; ok {
			continue
		}
		if it.WeaponType == enums.WEAPON_NONE {
			continue
		}
		var kind WeaponKind
		switch it.WeaponType {
		case enums.WEAPON_AXE, enums.WEAPON_SWORD, enums.WEAPON_CLUB, enums.WEAPON_FIST:
			kind = WeaponKindMelee
		case enums.WEAPON_DIST:
			if it.AmmoType != enums.AMMO_NONE {
				continue
			}
			kind = WeaponKindDistance
		case enums.WEAPON_AMMO:
			kind = WeaponKindDistance
		default:
			continue
		}
		weapon := newWeapon(w.deps, w.iface, kind)
		weapon.configureWeapon(it.ID)
		w.weapons[uint32(it.ID)] = weapon
	}
	w.specs = nil
	return true
}

func (w *Weapons) scriptBaseName() string { return "weapons" }

func (w *Weapons) clear() {
	w.weapons, w.specs = map[uint32]*Weapon{}, nil
	w.iface.ReInitState()
}

func (w *Weapons) getInterface() *luavm.Interface { return w.iface }

func (w *Weapons) getEvent(nodeName string) event {
	switch tools.AsLowerCaseString(nodeName) {
	case "melee":
		return newWeapon(w.deps, w.iface, WeaponKindMelee)
	case "distance", "ammunition", "ammo":
		return newWeapon(w.deps, w.iface, WeaponKindDistance)
	case "wand", "rod":
		return newWeapon(w.deps, w.iface, WeaponKindWand)
	}
	return nil
}

func (w *Weapons) registerEvent(ev event, _ *tools.XMLNode, override bool) bool {
	weapon, ok := ev.(*Weapon)
	if !ok {
		return false
	}
	if _, dup := w.weapons[uint32(weapon.id)]; !dup || override {
		bindEvent(w.weapons, uint32(weapon.id), weapon)
		w.specs = nil
		return true
	}
	w.deps.log("[Warning - Weapons::registerEvent] Duplicate registered item with id: " + strconv.FormatUint(uint64(weapon.id), 10) + "\n")
	return false
}
