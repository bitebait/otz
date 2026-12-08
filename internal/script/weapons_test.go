// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func FuzzWeaponsXML(f *testing.F) {
	const seed = `<weapons>
		<melee id="100" level="23" function="default"/>
		<distance id="101" function="default"/>
		<wand id="102" mana="5" min="3" max="8" function="default"/>
		<melee id="65636" level="99" function="default"/>
		<melee id="999" function="default"/>
		<melee function="default"/>
	</weapons>`
	const rod = `<weapons><rod id="102" level="invalid" script="cdata"><![CDATA[return true]]></rod></weapons>`
	f.Add(seed)
	f.Add(rod)
	f.Add(`<weapons><melee`)
	f.Add(`<melee/>`)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		d := fuzzDeps(t)
		d.Items = &fakeItems{types: map[int32]*items.ItemType{
			100: {ID: 100},
			101: {ID: 101, HitChance: 80},
			102: {ID: 102},
		}}
		w := NewWeapons(d)
		loaded := fuzzEvents(t, source, d, w)
		for id, weapon := range w.weapons {
			if weapon.ID() != id || w.GetWeapon(id) != weapon {
				t.Fatalf("inconsistent weapon lookup for %d", id)
			}
		}
		if source == seed {
			melee, distance, wand := w.GetWeapon(100), w.GetWeapon(101), w.GetWeapon(102)
			if !loaded || melee == nil || melee.Kind != WeaponKindMelee || melee.ReqLevel() != 23 ||
				distance == nil || distance.Kind != WeaponKindDistance ||
				wand == nil || wand.Kind != WeaponKindWand || wand.Mana() != 5 || w.GetWeapon(999) == nil ||
				len(w.weapons) != 4 {
				t.Fatal("expected configured weapons and legacy registration for the missing catalog ID")
			}
			if hit, _, _ := distance.HitChance(); hit != 80 {
				t.Fatalf("distance hit chance = %d, want 80 from the catalog", hit)
			}
			if min, max := wand.WandRange(); min != 3 || max != 8 {
				t.Fatalf("wand range = [%d, %d], want [3, 8]", min, max)
			}
		}
		if source == rod {
			weapon := w.GetWeapon(102)
			if !loaded || weapon == nil || weapon.Kind != WeaponKindWand || weapon.ReqLevel() != 0 || weapon.ScriptID() == 0 {
				t.Fatal("expected a scripted rod with the legacy numeric fallback")
			}
		}
	})
}

func TestWeaponSpecs(t *testing.T) {
	w := newTestWorld(t)
	h := w.hooks
	base := world.NewCombatParams()
	base.Type, base.BlockedByArmor, base.BlockedByShield = enums.COMBAT_PHYSICALDAMAGE, true, true

	sword := h.Weapon(2376)
	if sword == nil || sword.Kind != world.WeaponMelee || sword.ID != 2376 || sword.Scripted || !sword.Enabled || !sword.Swing ||
		!reflect.DeepEqual(sword.Params, base) || sword.ElementType != enums.COMBAT_NONE || sword.ElementDamage != 0 || sword.HitChance != 0 {
		t.Fatalf("sword: %+v", sword)
	}
	spike := h.Weapon(7869)
	if spike == nil || spike.Kind != world.WeaponMelee || spike.ElementType != enums.COMBAT_ENERGYDAMAGE || spike.ElementDamage != 4 {
		t.Fatalf("spike sword: %+v", spike)
	}

	arrow := h.Weapon(2544)
	arrowParams := base
	arrowParams.BlockedByShield, arrowParams.Distance = false, uint8(enums.SHOOT_EFFECT_ARROW)
	if arrow == nil || arrow.Kind != world.WeaponDistance || arrow.Scripted || arrow.Swing || arrow.AmmoAction != enums.AMMOACTION_REMOVECOUNT ||
		arrow.HitChance != -1 || arrow.MaxHitChance != 90 || arrow.BreakChance != 0 || arrow.AmmoAttack != 25 ||
		!reflect.DeepEqual(arrow.Params, arrowParams) {
		t.Fatalf("arrow: %+v", arrow)
	}
	if h.Weapon(2456) != nil {
		t.Fatal("the bow 2456 should not have registered weapon")
	}

	wand := h.Weapon(2190)
	wandParams := world.NewCombatParams()
	wandParams.Type, wandParams.Distance = enums.COMBAT_ENERGYDAMAGE, uint8(w.d.Items.Get(2190).ShootType)
	if wand == nil || wand.Kind != world.WeaponWand || wand.Level != 7 || wand.Mana != 2 || wand.MinChange != 8 || wand.MaxChange != 18 ||
		!wand.Enabled || !reflect.DeepEqual(wand.Params, wandParams) {
		t.Fatalf("wand: %+v", wand)
	}

	burst := h.Weapon(2546)
	it := w.d.Items.Get(2546)
	if burst == nil || burst.Kind != world.WeaponDistance || !burst.Scripted || burst.HitChance != it.HitChance || burst.HitChance != 100 ||
		burst.AmmoAttack != it.Attack || burst.AmmoAttack != 28 {
		t.Fatalf("burst arrow: %+v", burst)
	}
	if h.Weapon(1) != nil || h.Weapon(0) != nil {
		t.Fatal("item without weapon must return nil")
	}
	if h.Weapon(2376) != sword {
		t.Fatal("the spec must be the same value while nothing is reloaded")
	}
}

func TestWeaponSpecReload(t *testing.T) {
	w := newTestWorld(t)
	old := w.hooks.Weapon(2546)
	dir := t.TempDir() + "/"
	if err := os.MkdirAll(filepath.Join(dir, "weapons", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.d.DataDir = dir
	if err := os.WriteFile(dir+"weapons/weapons.xml", []byte(`<weapons><distance id="2546" level="9" event="buffer"><![CDATA[ return true ]]></distance></weapons>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !w.m.Weapons.Reload() {
		t.Fatal(w.log.String())
	}
	got := w.hooks.Weapon(2546)
	if got == old || got == nil || got.Level != 9 || !got.Scripted {
		t.Fatalf("reload: %+v", got)
	}
}

func TestBurstArrowOnUseWeapon(t *testing.T) {
	w := newTestWorld(t)
	target := w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(103, 100, 7)))
	handle := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{handle: target}
	spec := w.hooks.Weapon(2546)

	w.hooks.OnUseWeapon(nil, spec, handle, position.Position{})
	if w.log.Len() != 0 || len(w.host.combats) != 1 {
		t.Fatalf("hit: %d combats, log %s", len(w.host.combats), w.log.String())
	}
	hit := w.host.combats[0]
	params := world.NewCombatParams()
	params.Type, params.Impact, params.Distance = enums.COMBAT_PHYSICALDAMAGE, uint8(enums.MAGIC_EFFECT_FIRE_AREA), uint8(enums.SHOOT_EFFECT_BURSTARROW)
	params.BlockedByArmor, params.BlockedByShield = true, true
	cfg := w.d.Config.(*config.Config)
	level, magic := cfg.Double(config.FormulaLevel), cfg.Double(config.FormulaMagic)
	if hit.caster != w.p.id || hit.variant != (world.CombatVariant{Kind: world.VARIANT_NUMBER, Number: target.id}) ||
		!reflect.DeepEqual(hit.combat.Params, params) || hit.combat.Formula != (world.CombatFormula{Type: world.FORMULA_SKILL, MinA: 1, MaxA: 1, MinL: level, MaxL: level, MinM: magic, MaxM: magic}) ||
		!reflect.DeepEqual(hit.combat.Area, world.NewCombatArea([][]uint32{{1, 1, 1}, {1, 3, 1}, {1, 1, 1}}, nil)) {
		t.Fatalf("hit combat: %+v", hit)
	}

	max := int32(math.Ceil((2 * (float64(spec.AmmoAttack)*(10+5.8)/25 + float64(20-1)/10.)) / 1.0))
	if got := -int32(float64(max)*hit.combat.Formula.MaxA + hit.combat.Formula.MaxB); got != -max || got != -40 {
		t.Fatalf("maximum SKILL with the 2546: %d, expected -40", got)
	}

	miss := position.New(104, 101, 7)
	w.hooks.OnUseWeapon(nil, spec, nil, miss)
	if len(w.host.combats) != 2 || w.host.combats[1].variant != (world.CombatVariant{Kind: world.VARIANT_TARGETPOSITION, Pos: miss}) {
		t.Fatalf("error: %+v", w.host.combats)
	}
	if spec2 := w.hooks.Weapon(2544); spec2 != nil {
		w.hooks.OnUseWeapon(nil, spec2, handle, position.Position{})
		if len(w.host.combats) != 2 {
			t.Fatal("weapon without a script cannot call the Lua")
		}
	}
}

func TestOnUseWeaponVariants(t *testing.T) {
	w := newTestWorld(t)
	target := w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(103, 100, 7)))
	handle := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{handle: target}
	dir := t.TempDir() + "/"
	for _, sub := range []string{"scripts", "lib"} {
		if err := os.MkdirAll(filepath.Join(dir, "weapons", sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.d.DataDir = dir
	script := `function onUseWeapon(cid, var)
	seen = {cid = cid, type = var.type, number = var.number}
	if var.pos then seen.x, seen.y, seen.z, seen.stackpos = var.pos.x, var.pos.y, var.pos.z, var.pos.stackpos end
	calls = (calls or 0) + 1
	return false
end
`
	if err := os.WriteFile(dir+"weapons/scripts/probe.lua", []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	xml := `<weapons><distance id="2544" event="script" value="probe.lua"/>
		<distance id="2545" event="buffer"><![CDATA[ seenBuffer = {cid = cid, type = var.type, number = var.number, pos = var.pos} ]]></distance></weapons>`
	if err := os.WriteFile(dir+"weapons/weapons.xml", []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}
	w.log.Reset()
	if !w.m.Weapons.Reload() || w.log.Len() != 0 {
		t.Fatal(w.log.String())
	}
	L := w.m.Weapons.Interface().State()
	field := func(table, key string) lua.LValue {
		t.Helper()
		tbl, ok := L.GetGlobal(table).(*lua.LTable)
		if !ok {
			t.Fatalf("global %s missing; log: %s", table, w.log.String())
		}
		return tbl.RawGetString(key)
	}

	synthetic := w.hooks.Weapon(2544)
	if synthetic == nil || !synthetic.Scripted || w.hooks.Weapon(2546) != nil {
		t.Fatalf("reload: %+v", synthetic)
	}
	w.hooks.OnUseWeapon(nil, synthetic, handle, position.Position{})
	if field("seen", "cid") != lua.LNumber(w.p.id) || field("seen", "type") != lua.LNumber(1) || field("seen", "number") != lua.LNumber(target.id) {
		t.Fatalf("hit: %v", L.GetGlobal("seen"))
	}
	miss := position.New(105, 106, 7)
	w.hooks.OnUseWeapon(nil, synthetic, nil, miss)
	if field("seen", "type") != lua.LNumber(3) || field("seen", "x") != lua.LNumber(105) || field("seen", "y") != lua.LNumber(106) ||
		field("seen", "z") != lua.LNumber(7) || field("seen", "stackpos") != lua.LNumber(0) || field("seen", "number") != lua.LNil {
		t.Fatalf("error: %v", L.GetGlobal("seen"))
	}
	if w.log.Len() != 0 || L.GetGlobal("calls") != lua.LNumber(2) {
		t.Fatalf("the return false of the script is ignored: calls=%v, log: %s", L.GetGlobal("calls"), w.log.String())
	}

	buffered := w.hooks.Weapon(2545)
	w.hooks.OnUseWeapon(nil, w.hooks.Weapon(2545), handle, position.Position{})
	if buffered == nil || field("seenBuffer", "type") != lua.LNumber(1) || field("seenBuffer", "number") != lua.LNumber(target.id) ||
		field("seenBuffer", "cid") != lua.LNumber(w.p.id) {
		t.Fatalf("buffer with target: %v; log: %s", L.GetGlobal("seenBuffer"), w.log.String())
	}
	L.SetGlobal("seenBuffer", lua.LNil)
	w.log.Reset()
	w.hooks.OnUseWeapon(nil, buffered, nil, miss)
	if pos, ok := field("seenBuffer", "pos").(*lua.LTable); !ok || field("seenBuffer", "type") != lua.LNumber(3) ||
		pos.RawGetString("x") != lua.LNumber(105) || pos.RawGetString("y") != lua.LNumber(106) ||
		pos.RawGetString("z") != lua.LNumber(7) || pos.RawGetString("stackpos") != lua.LNumber(0) || w.log.Len() != 0 {
		t.Fatalf("buffer with position: %v; log: %q", L.GetGlobal("seenBuffer"), w.log.String())
	}
}
