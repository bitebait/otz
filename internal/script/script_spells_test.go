// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestWeaponDispatch(t *testing.T) {
	w := newTestWorld(t)
	regs := map[uint16]AuditRegistration{}
	for _, reg := range w.m.AuditRegistrations() {
		if reg.Mechanism == "weapons" {
			regs[uint16(reg.Selector.ID)] = reg
		}
	}
	var calls []AuditCall
	w.m.SetAuditObserver(func(call AuditCall) { calls = append(calls, call) })
	target := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{target: w.p}
	pos := position.New(101, 100, 7)
	for _, id := range []uint16{2545, 2546, 7366} {
		reg := regs[id]
		if reg.Mode != AuditScript || reg.Callback != "onUseWeapon" || reg.XMLIndex == 0 ||
			!strings.HasSuffix(reg.XMLFile, "/weapons/weapons.xml") {
			t.Fatalf("weapon %d registration: %+v", id, reg)
		}
		before := len(w.host.combats)
		spec := w.hooks.Weapon(id)
		w.hooks.OnUseWeapon(nil, spec, target, position.Position{})
		checkAuditPair(t, calls, reg, true)
		calls = nil
		w.hooks.OnUseWeapon(nil, spec, nil, pos)
		checkAuditPair(t, calls, reg, true)
		calls = nil
		if len(w.host.combats)-before < 2 || w.log.Len() != 0 {
			t.Fatalf("weapon %d combats: %d, log %q", id, len(w.host.combats)-before, w.log.String())
		}
	}
	native := w.hooks.Weapon(7838)
	if regs[7838].Mode != AuditNative || native == nil || native.Scripted {
		t.Fatal("7838 should select a native registration from the XML")
	}
	w.hooks.OnUseWeapon(nil, native, target, pos)
	if len(calls) != 0 {
		t.Fatalf("native registration went through Lua: %+v", calls)
	}
	w.hooks.AuditNativeWeapon(native, pos, func() {
		if len(calls) != 1 || calls[0].Phase != AuditEnter || calls[0].Position != pos {
			t.Fatalf("input before the native branch: %+v", calls)
		}
	})
	checkAuditPair(t, calls, regs[7838], nil)
	calls = nil
	copySpec := *native
	w.hooks.AuditNativeWeapon(&copySpec, pos, func() { calls = append(calls, AuditCall{}) })
	if len(calls) != 1 || calls[0].Phase != "" {
		t.Fatalf("unrelated specification assigned to the active registration: %+v", calls)
	}
}

func newMonsterSpellManager(root string) (*ScriptManager, *fakeHost, *bytes.Buffer) {
	log := new(bytes.Buffer)
	host := newFakeHost(nil)
	d := &Deps{DataDir: root + "/", Stack: luavm.NewEnvStack(log)}
	setTestPorts(d, host)
	return NewScriptManager(d), host, log
}

func TestMonsterSpellRequiresItsOwnCombat(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "spells/scripts/no-combat.lua", `function onCastSpell(cid, var) return true end`)
	writeFixture(t, root, "spells/scripts/combat.lua", `
		local combat = createCombatObject()
		function onCastSpell(cid, var) return doCombat(cid, combat, var) end
	`)
	m, _, log := newMonsterSpellManager(root)
	s := m.Spells
	t.Cleanup(s.Close)
	if !s.Interface().LoadBuffer(`
		playerCombat = createCombatObject()
		assert(setCombatFormula(playerCombat, COMBAT_FORMULA_LEVELMAGIC, -1, -10, -2, -20))
	`) {
		t.Fatalf("loading the player spell: %s", log)
	}
	playerCombatID := uint32(luavm.ToNumber(s.Interface().State().GetGlobal("playerCombat")))
	playerCombat := s.deps.runtime().combats[playerCombatID]
	want := playerCombat.combat.Formula
	spell := datapack.MonsterSpell{Script: "no-combat.lua", MinCombatValue: -5, MaxCombatValue: -10}
	if accepted, _ := s.LoadMonsterSpellScript(&spell); accepted || playerCombat.combat.Formula != want {
		t.Fatalf("script without combat changed the player spell: %+v", playerCombat.combat.Formula)
	}
	spell.Script = "combat.lua"
	if accepted, _ := s.LoadMonsterSpellScript(&spell); !accepted {
		t.Fatalf("script with its own combat was rejected: %s", log)
	}
	binding, ok := s.monsterScript(spell.ScriptRef)
	if !ok || binding.combat == playerCombat || binding.combat.combat.Formula != (world.CombatFormula{
		Type: world.FORMULA_VALUE, MinA: -5, MaxA: -10,
	}) || playerCombat.combat.Formula != want {
		t.Fatalf("incorrect binding to the monster spell: %+v", binding)
	}
}

func TestSpellsConfigure(t *testing.T) {
	f := newFixture(t)
	rune := f.item(2270)
	conj := f.item(2260)
	conj.Charges = 7
	f.write("data/spells/scripts/s.lua", "function onCastSpell(cid, var) return true end\n")
	f.write("data/spells/spells.xml", `<spells>
	<rune name="Test Rune" id="2270" charges="0" lvl="30" maglv="5" exhaustion="500" blocktype="solid" needtarget="1" event="script" value="s.lua">
		<vocation name="Paladin"/>
	</rune>
	<rune name="No Id" script="s.lua"/>
	<instant name="Test Spell" words="exori test" lvl="10" mana="20" soul="1" range="3" param="1" direction="1" blockwalls="0" limitRange="4" aggressive="0" selftarget="1" needweapon="1" needlearn="1" premium="1" enabled="0" blocking="1" script="s.lua"/>
	<instant name="Dup" words="exori test" script="s.lua"/>
	<instant name="Fire" words="exori fire" script="s.lua"/>
	<instant name="Nameless" words="a b" script="s.lua"/>
	<instant words="no name" script="s.lua"/>
	<instant name="Summon" words="utevo res" function="summonmonster"/>
	<instant name="Levitate" words="exani hur" function="levitate"/>
	<instant name="BadFn" words="bad fn" function="zap"/>
	<instant name="Casing" words="exori mas" blocktype="weird" script="s.lua"/>
	<conjure name="Conj" words="exevo con" conjureId="2260" reagentId="2261" function="conjureItem"/>
	<conjure name="Conj2" words="exevo con2" conjureId="2260" conjureCount="3" function="conjureRune"/>
	<conjure name="Conj3" words="exevo con3" script="s.lua"/>
</spells>`)
	sp := NewSpells(f.d)
	if !sp.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	r, i, c := sp.Counts()
	if r != 1 || i != 8 || c != 3 {
		t.Errorf("runes=%d instant=%d conjure=%d, want 1/8/3", r, i, c)
	}
	rs := sp.GetRuneSpell(2270)
	if rs == nil || rs.Name() != "Test Rune" || rs.Level() != 30 || rs.MagicLevel() != 5 || rs.Exhaustion() != 500 || !rs.NeedTarget() ||
		!rs.BlockingSolid() || rs.BlockingCreature() || rs.HasCharges() || !rs.AllowFarUse() || !rs.VocationMap()[3] || !rs.VocationMap()[7] {
		t.Errorf("rune: %+v", rs)
	}
	if rune.RuneLevel != 30 || rune.RuneMagLevel != 5 || rune.VocationString != "paladins" {
		t.Errorf("rune ItemType: lvl=%d maglv=%d voc=%q", rune.RuneLevel, rune.RuneMagLevel, rune.VocationString)
	}
	is := sp.GetInstantSpellByWords("exori test")
	if is == nil || is.Name() != "Test Spell" || is.Level() != 10 || is.Mana() != 20 || is.Soul() != 1 || is.Range() != 3 || !is.HasParam() ||
		!is.NeedDirection() || is.CheckLineOfSight() || is.LimitRange() != 4 || is.IsAggressive() || !is.SelfTarget() || !is.NeedWeapon() ||
		!is.IsLearnable() || !is.IsPremium() || is.IsEnabled() || !is.BlockingSolid() || !is.BlockingCreature() || is.Exhaustion() != 1000 {
		t.Errorf("instant spell: %+v", is)
	}
	if s := sp.GetInstantSpellByWords("utevo res"); s == nil || s.Function() != "summonmonster" || s.IsScripted() || !s.IsAggressive() {
		t.Errorf("summonmonster: %+v", s)
	}
	if s := sp.GetInstantSpellByWords("exani hur"); s == nil || s.Function() != "levitate" || s.IsAggressive() {
		t.Errorf("levitate: %+v", s)
	}
	if s := sp.GetInstantSpellByWords("exevo con"); s == nil || s.Conjure() == nil || s.Conjure().ConjureID() != 2260 ||
		s.Conjure().ConjureCount() != 7 || s.Conjure().ConjureReagentID() != 2261 || s.IsAggressive() || s.Function() != "conjureitem" {
		t.Errorf("conjure spell (default charges in items.xml = 7): %+v", s)
	}
	if s := sp.GetInstantSpellByWords("exevo con2"); s == nil || s.Conjure().ConjureCount() != 3 {
		t.Errorf("conjure spell with conjureCount: %+v", s)
	}
	f.wantLog(
		"Error: [RuneSpell::configureSpell] Rune spell without id.",
		"[Warning - Spells::registerEvent] Duplicate registered instant spell with words: exori test",
		"Error: [Spell::configureSpell] Spell without name.",
		"[Warning - InstantSpell::loadFunction] Function \"zap\" does not exist.",
		"[Warning - Spell::configureSpell] Blocktype \"weird\" does not exist.",
	)
}

func TestSpellsDuplicateRune(t *testing.T) {
	f := newFixture(t)
	rune := f.item(2270)
	f.write("data/spells/scripts/s.lua", "function onCastSpell(cid, var) return true end\n")
	f.write("data/spells/spells.xml", `<spells>
	<rune name="A" id="2270" lvl="30" script="s.lua"><vocation name="Paladin"/></rune>
	<rune name="B" id="2270" lvl="40" script="s.lua"/>
</spells>`)
	sp := NewSpells(f.d)
	sp.LoadFromXml()
	f.wantLog("[Warning - Spells::registerEvent] Duplicate registered rune with id: 2270")
	if r := sp.GetRuneSpell(2270); r == nil || r.Name() != "A" {
		t.Errorf("the first rune should remain: %+v", r)
	}
	if rune.RuneLevel != 40 || rune.VocationString != "" {
		t.Errorf("ItemType: lvl=%d voc=%q (duplicate overwrites the entry)", rune.RuneLevel, rune.VocationString)
	}
}

func TestSpellsReservedNames(t *testing.T) {
	f := newFixture(t)
	f.write("data/spells/scripts/s.lua", "function onCastSpell(cid, var) return true end\n")
	f.write("data/spells/spells.xml", `<spells>
	<instant name="Fire" words="a" script="s.lua"/>
	<instant name="HEALING" words="b" script="s.lua"/>
	<instant name="Firefield" words="c" script="s.lua"/>
	<instant name="Fire Bolt" words="d" script="s.lua"/>
</spells>`)
	sp := NewSpells(f.d)
	sp.LoadFromXml()
	got := f.takeLog()
	for _, want := range []string{"reserved name: fire", "reserved name: healing", "reserved name: firefield"} {
		if !strings.Contains(got, want) {
			t.Errorf("log missing %q:\n%s", want, got)
		}
	}
	if _, i, _ := sp.Counts(); i != 1 {
		t.Errorf("only 'Fire Bolt' should register, i=%d", i)
	}
}

func TestWeaponsConfigure(t *testing.T) {
	f := newFixture(t)
	sword := f.item(2400)
	sword.Abilities.ElementType = enums.COMBAT_FIREDAMAGE
	sword.Abilities.ElementDamage = 9
	bow := f.item(2455)
	bow.AmmoType = enums.AMMO_ARROW
	bow.AmmoAction = enums.AMMOACTION_REMOVECOUNT
	bow.HitChance = 80
	bow.ShootType = enums.SHOOT_EFFECT_ARROW
	bow.Attack = 5
	wand := f.item(2190)
	wand.ShootType = enums.SHOOT_EFFECT_SMALLSTONE
	f.write("data/weapons/scripts/w.lua", "function onUseWeapon(cid, var) return true end\n")
	f.write("data/weapons/weapons.xml", `<weapons>
	<melee id="2400" level="20" maglv="2" unproperly="1" swing="0" type="fire" mana="5" manapercent="10" soul="1" exhaust="900" premium="yes" event="script" value="w.lua">
		<vocation name="Knight"/>
	</melee>
	<distance id="2455" event="function" value="default"/>
	<wand id="2190" min="10" max="20" event="script" value="w.lua"/>
	<rod id="2190" event="script" value="w.lua"/>
	<melee level="3" event="script" value="w.lua"/>
	<ammunition id="3446" event="script" value="w.lua"/>
</weapons>`)
	w := NewWeapons(f.d)
	if !w.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	if total, melee, dist, wand := w.Count(); total != 4 || melee != 1 || dist != 2 || wand != 1 {
		t.Errorf("total=%d melee=%d distance=%d wand=%d", total, melee, dist, wand)
	}
	m := w.GetWeapon(2400)
	if m == nil || m.ReqLevel() != 20 || m.ReqMagLv() != 2 || !m.IsWieldedUnproperly() || m.Swing() || m.CombatType() != enums.COMBAT_FIREDAMAGE ||
		m.Mana() != 5 || m.ManaPercent() != 10 || m.Soul() != 1 || m.Exhaustion() != 900 || !m.IsPremium() ||
		m.ElementType() != enums.COMBAT_FIREDAMAGE || m.ElementDamage() != 9 || !m.VocationMap()[4] {
		t.Errorf("melee: %+v", m)
	}
	if sword.MinReqLevel != 20 || sword.MinReqMagicLevel != 2 || sword.VocationString != "knights" ||
		sword.WieldInfo != uint32(enums.WIELDINFO_LEVEL|enums.WIELDINFO_MAGLV|enums.WIELDINFO_PREMIUM|enums.WIELDINFO_VOCREQ) {
		t.Errorf("sword ItemType: %+v", sword)
	}
	if d := w.GetWeapon(2455); d == nil || d.Kind != WeaponKindDistance || d.Function() != "default" || d.IsScripted() {
		t.Errorf("distance: %+v", d)
	} else if hit, max, _ := d.HitChance(); hit != 80 || max != 90 {
		t.Errorf("hitChance=%d maxHitChance=%d (bow with ammunition: 90)", hit, max)
	}
	if x := w.GetWeapon(2190); x == nil || x.Kind != WeaponKindWand || x.minChange != 10 || x.maxChange != 20 {
		t.Errorf("wand: %+v", x)
	}
	f.wantLog(
		"Error: [Weapon::configureEvent] Weapon without id.",
		"[Warning - Weapons::registerEvent] Duplicate registered item with id: 2190",
	)
}

func TestWeaponConfigureWithEmptyItemCatalog(t *testing.T) {
	d := &Deps{Items: &items.Catalog{}}
	const id = 2376
	for _, kind := range []WeaponKind{WeaponKindMelee, WeaponKindDistance, WeaponKindWand} {
		w := newWeapon(d, nil, kind)
		if !w.configureWeapon(id) || w.id != id {
			t.Errorf("type %d: id = %d", kind, w.id)
		}
	}
}

func TestWeaponsLoadDefaults(t *testing.T) {
	f := newFixture(t)
	sword := f.item(1)
	sword.WeaponType = enums.WEAPON_SWORD
	bow := f.item(2)
	bow.WeaponType, bow.AmmoType = enums.WEAPON_DIST, enums.AMMO_ARROW
	star := f.item(3)
	star.WeaponType = enums.WEAPON_DIST
	ammo := f.item(4)
	ammo.WeaponType = enums.WEAPON_AMMO
	shield := f.item(5)
	shield.WeaponType = enums.WEAPON_SHIELD
	f.write("data/weapons/weapons.xml", `<weapons><melee id="1" event="function" value="default"/></weapons>`)
	w := NewWeapons(f.d)
	w.LoadFromXml()
	w.LoadDefaults()
	for id, kind := range map[uint32]WeaponKind{1: WeaponKindMelee, 3: WeaponKindDistance, 4: WeaponKindDistance} {
		if x := w.GetWeapon(id); x == nil || x.Kind != kind {
			t.Errorf("default weapon for %d: %+v", id, x)
		}
	}
	if w.GetWeapon(2) != nil || w.GetWeapon(5) != nil {
		t.Error("bow with ammunition and shield should have no default weapon")
	}
}

func TestWeaponsFieldTypes(t *testing.T) {
	f := newFixture(t)
	neg := f.item(2400)
	wrapped := f.item(70000 - 65536)
	f.write("data/weapons/scripts/w.lua", "function onUseWeapon(cid, var) return true end\n")
	f.write("data/weapons/weapons.xml", `<weapons>
	<melee id="2400" level="-5" maglv="3" event="script" value="w.lua"/>
	<melee id="70000" level="1" event="script" value="w.lua"/>
</weapons>`)
	w := NewWeapons(f.d)
	if !w.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	m := w.GetWeapon(2400)
	if m == nil || m.ReqLevel() != uint32(0xFFFFFFFB) || m.ReqMagLv() != 3 {
		t.Errorf("sword: %+v", m)
	}
	if neg.WieldInfo != uint32(enums.WIELDINFO_MAGLV) || neg.MinReqLevel != 0xFFFFFFFB || neg.MinReqMagicLevel != 3 {
		t.Errorf("ItemType for the negative level: %+v", neg)
	}
	if x := w.GetWeapon(4464); x == nil || x.ID() != 4464 || wrapped.WieldInfo != uint32(enums.WIELDINFO_LEVEL) {
		t.Errorf("id 70000 should truncate to 4464: %+v", x)
	}
}

func TestSpellsSpellExists(t *testing.T) {
	f := newFixture(t)
	f.item(2268)
	f.write("data/spells/scripts/s.lua", "function onCastSpell(cid, var) return true end\n")
	f.write("data/spells/spells.xml", `<spells>
	<rune name="Sudden Death" id="2268" allowfaruse="1" charges="3" lvl="45" event="script" value="s.lua"/>
	<instant name="Light Healing" words="exura" lvl="8" mana="20" event="script" value="s.lua"/>
	<instant name="Light Healing" words="exura z" lvl="80" event="script" value="s.lua"/>
	<conjure name="Conjure Arrow" words="exevo con" lvl="13" event="script" value="s.lua"/>
</spells>`)
	sp := NewSpells(f.d)
	if !sp.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	for name, want := range map[string]bool{
		"sudden death": true, "SUDDEN DEATH": true, "light healing": true, "Light Healing": true,
		"Conjure Arrow": true, "exura": false, "Missing Spell": false, "": false,
	} {
		if got := sp.SpellExists(name); got != want {
			t.Errorf("SpellExists(%q) = %v, want %v", name, got, want)
		}
	}
	for name, level := range map[string]int32{"LIGHT HEALING": 8, "conjure arrow": 13} {
		if got := sp.GetInstantSpellByName(name); got == nil || got.Level() != level {
			t.Errorf("GetInstantSpellByName(%q) = %v, want level %d", name, got, level)
		}
	}
	for _, name := range []string{"Sudden Death", "exura", "missing"} {
		if sp.GetInstantSpellByName(name) != nil {
			t.Errorf("GetInstantSpellByName(%q) unexpectedly found an instant spell", name)
		}
	}
}

func (u *fakeUnit) HideHealth() bool { return u.hiddenHealth }

func (u *fakeUnit) SpeakType() enums.SpeakClasses { return u.speakType }

func (u *fakeUnit) SetSpeakType(class enums.SpeakClasses) { u.speakType = class }

func (u *fakeUnit) SetMaxHealth(v uint32) { u.maxHealth = int32(v) }

func (u *fakeUnit) SetMaxMana(v uint32) { u.maxMana = int32(v) }

func (u *fakeUnit) SetDropLoot(drop bool) { u.dropLoot = append(u.dropLoot, drop) }

func (u *fakeUnit) BaseSpeed() uint32 { return u.baseSpeed }

func (h *fakeHost) SetHideHealth(c Creature, hide bool) {
	h.hideHealth = append(h.hideHealth, hide)
	c.(*fakeUnit).hiddenHealth = hide
}

func (h *fakeHost) MonsterSetTarget(m, target Creature) bool {
	h.targets = append(h.targets, [2]uint32{m.ID(), target.ID()})
	return target.AsPlayer() != nil
}

func (h *fakeHost) MonsterChangeTarget(m Creature) bool {
	h.change = append(h.change, m.ID())
	return true
}

func (h *fakeHost) CombatDispel(caster, target uint32, params world.CombatParams) bool {
	h.dispels = append(h.dispels, combatDispel{caster, target, params})
	return false
}

func (h *fakeHost) ChangeSpeed(c Creature, delta int32) {
	h.speedDelta = append(h.speedDelta, delta)
	c.(*fakeUnit).speed += delta
}

type combatTileTrace []position.Position

func (trace *combatTileTrace) OnTile(_ *world.Creature, pos position.Position) {
	*trace = append(*trace, pos)
}

type directCombatCall struct {
	caster, target uint32
	pos            position.Position
	area           *world.CombatArea
	params         world.CombatParams
}

func (h *fakeHost) CombatCondition(caster, target uint32, params world.CombatParams) bool {
	h.directCombat = append(h.directCombat, directCombatCall{caster: caster, target: target, params: params})
	return false
}

func (h *fakeHost) CombatAreaCondition(caster uint32, pos position.Position, area *world.CombatArea, params world.CombatParams) bool {
	h.directCombat = append(h.directCombat, directCombatCall{caster: caster, pos: pos, area: area, params: params})
	return false
}

func (h *fakeHost) CombatAreaDispel(caster uint32, pos position.Position, area *world.CombatArea, params world.CombatParams) bool {
	h.directCombat = append(h.directCombat, directCombatCall{caster: caster, pos: pos, area: area, params: params})
	return false
}

func (u *fakeUnit) PartyMembers() []*world.Player { return u.party }

type instantTargetCall struct {
	param                    string
	hasParam, allowDirection bool
}

func (h *fakeHost) SearchPlayerSpell(_ uint32, param string) bool {
	h.spellCalls = append(h.spellCalls, "searchplayer")
	h.nativeParam = param
	return !h.refuseNative
}

func (h *fakeHost) LevitateSpell(_ uint32, param string) bool {
	h.spellCalls = append(h.spellCalls, "levitate")
	h.nativeParam = param
	return !h.refuseNative
}

func (h *fakeHost) IllusionSpell(_ uint32, param string) bool {
	h.spellCalls = append(h.spellCalls, "illusion")
	h.nativeParam = param
	return !h.refuseNative
}

func (h *fakeHost) ChameleonSpell(_ uint32, pos position.Position) bool {
	h.spellCalls = append(h.spellCalls, "chameleon")
	h.chameleonPos = pos
	return !h.refuseNative
}

var fixtureSeq int

func (w *testWorld) loadSpells(t *testing.T, xml string) {
	t.Helper()
	doc, err := tools.ParseXML("test.xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Root.Children {
		if n.Type == tools.ElementNode && !w.m.Spells.ParseEventNode(n, "", false) {
			t.Fatalf("spell fixture failed to load: %s", w.log.String())
		}
	}
}

func (w *testWorld) castBody(t *testing.T, body string) enums.ReturnValue {
	t.Helper()
	fixtureSeq++
	words := fmt.Sprintf("fixture body %d", fixtureSeq)
	w.loadSpells(t, fmt.Sprintf(`<spells><instant name="Body %d" words="%s" selftarget="1" script="cdata"><![CDATA[
%s
return true
]]></instant></spells>`, fixtureSeq, words, body))
	w.host.spellCalls, w.host.combats = nil, nil
	w.log.Reset()
	return w.hooks.OnSpellSay(nil, words)
}

func (w *testWorld) mustCast(t *testing.T, body string) {
	t.Helper()
	if got := w.castBody(t, body); got != enums.RET_NOERROR || w.log.Len() != 0 {
		t.Fatalf("body rejected: %v\n%s\nbody:\n%s", got, w.log.String(), body)
	}
}

func (w *testWorld) assemble(t *testing.T, code string) {
	t.Helper()
	w.log.Reset()
	if !w.m.Spells.Interface().LoadBuffer(code) {
		t.Fatalf("assembly failed: %s", w.log.String())
	}
}

func (w *testWorld) global(name string) lua.LValue {
	return w.m.Spells.Interface().State().GetGlobal(name)
}

func (w *testWorld) globalNum(t *testing.T, name string) uint32 {
	t.Helper()
	n, ok := w.global(name).(lua.LNumber)
	if !ok {
		t.Fatalf("global %s = %v, want a number", name, w.global(name))
	}
	return uint32(n)
}

func (w *testWorld) lastCombat(t *testing.T) combatCall {
	t.Helper()
	if len(w.host.combats) == 0 {
		t.Fatalf("no combat calls; log: %s", w.log.String())
	}
	return w.host.combats[len(w.host.combats)-1]
}

func (w *testWorld) castCombatSpell(t *testing.T, words string) combatCall {
	t.Helper()
	w.host.spellCalls, w.host.combats = nil, nil
	w.log.Reset()
	if got := w.hooks.OnSpellSay(nil, words); got != enums.RET_NOERROR || w.log.Len() != 0 {
		t.Fatalf("%q: %v, calls %v, log: %s", words, got, w.host.spellCalls, w.log.String())
	}
	return w.lastCombat(t)
}

var (
	runeFrom   = position.NewEx(0xFFFF, 6, 0, 0)
	runeTarget = position.NewEx(104, 100, 7, 2)
)
