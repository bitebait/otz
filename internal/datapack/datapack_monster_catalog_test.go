// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMonsterRealEveryFile(t *testing.T) {
	monReal(t)
	cat := monShared.cat
	ents := monEntries(t, filepath.Join(refData, "monster/monsters.xml"))
	flagBools := []string{"summonable", "attackable", "hostile", "illusionable", "convinceable", "pushable",
		"canpushitems", "canpushcreatures", "hidename", "hidehealth", "lureable", "walkable"}

	totals := map[string]int{}
	discarded := map[string]int{}
	for i, e := range ents {
		r := readEls(t, filepath.Join(refData, "monster", e.File))
		mt := monShared.hookM.ByID(uint32(i + 1))
		where := e.Name + " (" + e.File + ")"
		if mt == nil || mt.RegisteredName != e.Name {
			t.Fatalf("%s: unexpected entry at ID %d: %+v; loader warnings: %v", where, i+1, mt, monShared.hookW)
		}

		if mt.Name != r.Attr["name"] {
			t.Errorf("%s: Name %q", where, mt.Name)
		}
		wantDesc := "a " + strings.ToLower(r.Attr["name"])
		if v, ok := r.Attr["nameDescription"]; ok {
			wantDesc = v
		}
		if mt.NameDescription != wantDesc {
			t.Errorf("%s: NameDescription %q, expected %q", where, mt.NameDescription, wantDesc)
		}
		wantRace := enums.RACE_BLOOD
		if v, ok := r.Attr["race"]; ok {
			switch strings.ToLower(v) {
			case "venom":
				wantRace = enums.RACE_VENOM
			case "blood":
				wantRace = enums.RACE_BLOOD
			case "undead":
				wantRace = enums.RACE_UNDEAD
			case "fire":
				wantRace = enums.RACE_FIRE
			case "energy":
				wantRace = enums.RACE_ENERGY
			default:
				t.Errorf("%s: race %q outside of the table of the test", where, v)
			}
		}
		if mt.Race != wantRace {
			t.Errorf("%s: Race %v, expected %v", where, mt.Race, wantRace)
		}
		if v, ok := r.Attr["experience"]; ok && mt.Experience != uint64(monInt(v)) {
			t.Errorf("%s: Experience %d", where, mt.Experience)
		}
		if v, ok := r.Attr["speed"]; ok && mt.BaseSpeed != monInt(v) {
			t.Errorf("%s: BaseSpeed %d", where, mt.BaseSpeed)
		}
		if v, ok := r.Attr["manacost"]; ok && mt.ManaCost != uint32(monInt(v)) {
			t.Errorf("%s: ManaCost %d", where, mt.ManaCost)
		}

		if hs := r.kids("health"); len(hs) != 1 || mt.Health != monInt(hs[0].Attr["now"]) || mt.HealthMax != monInt(hs[0].Attr["max"]) {
			t.Errorf("%s: health %d/%d", where, mt.Health, mt.HealthMax)
		}
		if ls := r.kids("look"); len(ls) == 1 {
			l := ls[0]
			if v, ok := l.Attr["type"]; ok {
				want := enums.Outfit{LookType: uint16(monInt(v)), LookHead: uint8(monInt(l.Attr["head"])), LookBody: uint8(monInt(l.Attr["body"])),
					LookLegs: uint8(monInt(l.Attr["legs"])), LookFeet: uint8(monInt(l.Attr["feet"])), LookAddons: uint8(monInt(l.Attr["addons"]))}
				if mt.Outfit != want {
					t.Errorf("%s: outfit %+v, expected %+v", where, mt.Outfit, want)
				}
			} else if v, ok := l.Attr["typeex"]; ok {
				if mt.Outfit != (enums.Outfit{LookTypeEx: uint16(monInt(v))}) {
					t.Errorf("%s: outfit typeex %+v", where, mt.Outfit)
				}
			}
			if mt.LookCorpse != monInt(l.Attr["corpse"]) {
				t.Errorf("%s: corpse %d", where, mt.LookCorpse)
			}
			totals["look"]++
		}
		if tcs := r.kids("targetchange"); len(tcs) == 1 {
			sp, _ := tcs[0].first("speed", "interval")
			if mt.ChangeTargetSpeed != max(1, monInt(sp)) || mt.ChangeTargetChance != monInt(tcs[0].Attr["chance"]) {
				t.Errorf("%s: targetchange %d/%d", where, mt.ChangeTargetSpeed, mt.ChangeTargetChance)
			}
		}

		wantB := map[string]bool{"attackable": true, "hostile": true, "pushable": true}
		wantI := map[string]int32{"staticattack": 95, "targetdistance": 1, "lightlevel": 0, "lightcolor": 0, "runonhealth": 0, "lootmessage": -1}
		nflags := 0
		for _, fl := range r.kids("flags") {
			for _, f := range fl.kids("flag") {
				nflags++
				for _, b := range flagBools {
					if v, ok := f.Attr[b]; ok {
						wantB[b] = monBool(v)
					}
				}
				for k := range wantI {
					if v, ok := f.Attr[k]; ok {
						n := monInt(v)
						if k == "staticattack" && (n < 0 || n > 100) {
							n = 0
						}
						if k == "targetdistance" {
							n = max(1, n)
						}
						wantI[k] = n
					}
				}
			}
			if wantB["canpushcreatures"] && wantB["pushable"] {
				wantB["pushable"] = false
			}
		}
		totals["flag"] += nflags
		gotB := map[string]bool{"summonable": mt.IsSummonable, "attackable": mt.IsAttackable, "hostile": mt.IsHostile,
			"illusionable": mt.IsIllusionable, "convinceable": mt.IsConvinceable, "pushable": mt.Pushable,
			"canpushitems": mt.CanPushItems, "canpushcreatures": mt.CanPushCreatures, "hidename": mt.HideName,
			"hidehealth": mt.HideHealth, "lureable": mt.IsLureable, "walkable": mt.IsWalkable}
		for _, b := range flagBools {
			if gotB[b] != wantB[b] {
				t.Errorf("%s: flag %s = %v, expected %v", where, b, gotB[b], wantB[b])
			}
		}
		gotI := map[string]int32{"staticattack": int32(mt.StaticAttackChance), "targetdistance": mt.TargetDistance, "lightlevel": mt.LightLevel,
			"lightcolor": mt.LightColor, "runonhealth": mt.RunAwayHealth, "lootmessage": mt.LootMessage}
		for k, w := range wantI {
			if gotI[k] != w {
				t.Errorf("%s: flag %s = %d, expected %d", where, k, gotI[k], w)
			}
		}

		wantDef, wantArm := int32(0), int32(0)
		for _, d := range r.kids("defenses") {
			if v, ok := d.Attr["defense"]; ok {
				wantDef = monInt(v)
			}
			if v, ok := d.Attr["armor"]; ok {
				wantArm = monInt(v)
			}
		}
		if mt.Defense != wantDef || mt.Armor != wantArm {
			t.Errorf("%s: defense/armor %d/%d, expected %d/%d", where, mt.Defense, mt.Armor, wantDef, wantArm)
		}
		for _, side := range []struct {
			sect, elem string
			got        []MonsterSpell
		}{{"attacks", "attack", mt.Attacks}, {"defenses", "defense", mt.Defenses}} {
			var want []*referenceElement
			for _, s := range r.kids(side.sect) {
				for _, a := range s.kids(side.elem) {
					nm := strings.ToLower(a.Attr["name"])
					if _, sc := a.Attr["script"]; sc || monBuiltin[nm] || monShared.spell[nm] {
						want = append(want, a)
					}
				}
			}
			if len(side.got) != len(want) {
				t.Errorf("%s: %s = %d, expected %d", where, side.sect, len(side.got), len(want))
				continue
			}
			totals[side.elem] += len(want)
			for k, a := range want {
				g := side.got[k]
				if g.Name != a.Attr["name"] {
					t.Errorf("%s: %s[%d].Name = %q", where, side.sect, k, g.Name)
				}
				iv, _ := a.first("speed", "interval")
				wantIv := uint32(2000)
				if _, ok := a.first("speed", "interval"); ok {
					wantIv = uint32(max(1, monInt(iv)))
				}
				if g.Interval != wantIv {
					t.Errorf("%s: %s[%d] (%s).Interval = %d, expected %d", where, side.sect, k, g.Name, g.Interval, wantIv)
				}
				wantCh := uint32(100)
				if v, ok := a.Attr["chance"]; ok {
					if n := monInt(v); n >= 0 && n <= 100 {
						wantCh = uint32(n)
					}
				}
				if g.Chance != wantCh {
					t.Errorf("%s: %s[%d] (%s).Chance = %d, expected %d", where, side.sect, k, g.Name, g.Chance, wantCh)
				}
				if g.Kind != MonsterSpellMelee {
					wantRange := uint32(0)
					if v, ok := a.Attr["range"]; ok {
						wantRange = uint32(min(22, max(0, monInt(v))))
					}
					mn, mx := monInt(a.Attr["min"]), monInt(a.Attr["max"])
					if abs32(mn) > abs32(mx) {
						mn, mx = mx, mn
					}
					if g.Range != wantRange || g.MinCombatValue != mn || g.MaxCombatValue != mx {
						t.Errorf("%s: %s[%d] (%s) range/min/max = %d/%d/%d, expected %d/%d/%d", where, side.sect, k, g.Name,
							g.Range, g.MinCombatValue, g.MaxCombatValue, wantRange, mn, mx)
					}
				}
			}
		}

		var voices, summons, events int
		var vTexts []string
		for _, v := range r.kids("voices") {
			for _, k := range v.kids("voice") {
				voices++
				vTexts = append(vTexts, k.Attr["sentence"])
			}
			sp, _ := v.first("speed", "interval")
			if mt.YellSpeedTicks != uint32(monInt(sp)) || mt.YellChance != uint32(monInt(v.Attr["chance"])) {
				t.Errorf("%s: voices %d/%d", where, mt.YellSpeedTicks, mt.YellChance)
			}
		}
		if len(mt.Voices) != voices {
			t.Errorf("%s: voices %d, expected %d", where, len(mt.Voices), voices)
		}
		for k := range mt.Voices {
			if k < len(vTexts) && mt.Voices[k].Text != vTexts[k] {
				t.Errorf("%s: voice %d = %q", where, k, mt.Voices[k].Text)
			}
		}
		totals["voice"] += voices
		for _, s := range r.kids("summons") {
			if v, ok := s.first("maxSummons", "max"); ok && mt.MaxSummons != monInt(v) {
				t.Errorf("%s: MaxSummons %d", where, mt.MaxSummons)
			}
			for _, k := range s.kids("summon") {
				if _, ok := k.Attr["name"]; ok {
					if summons < len(mt.Summons) && mt.Summons[summons].Name != k.Attr["name"] {
						t.Errorf("%s: summon %d = %q", where, summons, mt.Summons[summons].Name)
					}
					summons++
				}
			}
		}
		if len(mt.Summons) != summons {
			t.Errorf("%s: summons %d, expected %d", where, len(mt.Summons), summons)
		}
		totals["summon"] += summons
		for _, s := range r.kids("script") {
			for _, k := range s.kids("event") {
				if events < len(mt.Scripts) && mt.Scripts[events] != k.Attr["name"] {
					t.Errorf("%s: event %d = %q", where, events, mt.Scripts[events])
				}
				events++
			}
		}
		if len(mt.Scripts) != events {
			t.Errorf("%s: events %d, expected %d", where, len(mt.Scripts), events)
		}
		totals["event"] += events

		wantEl := map[enums.CombatType]int32{}
		for _, es := range r.kids("elements") {
			for _, el := range es.kids("element") {
				for _, c := range []struct {
					tags []string
					t    enums.CombatType
				}{
					{[]string{"firePercent"}, enums.COMBAT_FIREDAMAGE}, {[]string{"energyPercent"}, enums.COMBAT_ENERGYDAMAGE},
					{[]string{"icePercent"}, enums.COMBAT_ICEDAMAGE}, {[]string{"poisonPercent", "earthPercent"}, enums.COMBAT_EARTHDAMAGE},
					{[]string{"holyPercent"}, enums.COMBAT_HOLYDAMAGE}, {[]string{"deathPercent"}, enums.COMBAT_DEATHDAMAGE},
					{[]string{"drownPercent"}, enums.COMBAT_DROWNDAMAGE}, {[]string{"physicalPercent"}, enums.COMBAT_PHYSICALDAMAGE},
					{[]string{"lifeDrainPercent"}, enums.COMBAT_LIFEDRAIN}, {[]string{"manaDrainPercent"}, enums.COMBAT_MANADRAIN},
					{[]string{"healingPercent"}, enums.COMBAT_HEALING}, {[]string{"undefinedPercent"}, enums.COMBAT_UNDEFINEDDAMAGE},
				} {
					if v, ok := el.first(c.tags...); ok {
						wantEl[c.t] = monInt(v)
						break
					}
				}
				totals["element"]++
			}
		}
		if len(mt.Elements) != len(wantEl) {
			t.Errorf("%s: elements %v, expected %v", where, mt.Elements, wantEl)
		}
		for k, v := range wantEl {
			if mt.Elements[k] != v {
				t.Errorf("%s: element %v = %d, expected %d", where, k, mt.Elements[k], v)
			}
		}
		var wantDmg, wantCond int32
		byName := map[string][2]int32{
			"physical":  {int32(enums.COMBAT_PHYSICALDAMAGE), enums.ConditionPhysical},
			"energy":    {int32(enums.COMBAT_ENERGYDAMAGE), enums.ConditionEnergy},
			"fire":      {int32(enums.COMBAT_FIREDAMAGE), enums.ConditionFire},
			"earth":     {int32(enums.COMBAT_EARTHDAMAGE), enums.ConditionPoison},
			"poison":    {int32(enums.COMBAT_EARTHDAMAGE), enums.ConditionPoison},
			"ice":       {int32(enums.COMBAT_ICEDAMAGE), enums.ConditionFreezing},
			"holy":      {int32(enums.COMBAT_HOLYDAMAGE), enums.ConditionDazzled},
			"death":     {int32(enums.COMBAT_DEATHDAMAGE), enums.ConditionCursed},
			"drown":     {int32(enums.COMBAT_DROWNDAMAGE), enums.ConditionDrown},
			"lifedrain": {int32(enums.COMBAT_LIFEDRAIN), 0},
			"manadrain": {int32(enums.COMBAT_MANADRAIN), 0},
			"paralyze":  {0, enums.ConditionParalyze},
			"outfit":    {0, enums.ConditionOutfit},
			"drunk":     {0, enums.ConditionDrunk},
			"invisible": {0, enums.ConditionInvisible},
		}

		byAttr := map[string][2]int32{}
		for k, v := range byName {
			byAttr[k] = v
		}
		byAttr["physical"] = [2]int32{int32(enums.COMBAT_PHYSICALDAMAGE), 0}
		attrOrder := []string{"physical", "energy", "fire", "poison", "earth", "drown", "ice", "holy", "death",
			"lifedrain", "manadrain", "paralyze", "outfit", "drunk", "invisible"}
		for _, is := range r.kids("immunities") {
			for _, im := range is.kids("immunity") {
				totals["immunity"]++
				if nm, ok := im.Attr["name"]; ok {
					d := byName[strings.ToLower(nm)]
					wantDmg |= d[0]
					wantCond |= d[1]
					totals["immunity-name"]++
					continue
				}
				for _, tag := range attrOrder {
					if v, ok := im.Attr[tag]; ok && monBool(v) {
						wantDmg |= byAttr[tag][0]
						wantCond |= byAttr[tag][1]
						break
					}
				}
			}
		}
		if mt.DamageImmunities != wantDmg || mt.ConditionImmunities != wantCond {
			t.Errorf("%s: immunities %d/%d, expected %d/%d", where, mt.DamageImmunities, mt.ConditionImmunities, wantDmg, wantCond)
		}

		var wantLoot func(parent *referenceElement) []monLootWant
		wantLoot = func(parent *referenceElement) []monLootWant {
			var out []monLootWant
			for _, it := range parent.Kids {
				if it.Name != "item" {
					continue
				}
				w := monLootWant{id: uint16(monInt(it.Attr["id"])), count: 1, chance: 100000}
				if v, ok := it.first("count", "countmax"); ok {
					w.count = uint16(max(1, min(100, monInt(v))))
				}
				if v, ok := it.first("chance", "chance1"); ok {
					w.chance = uint32(min(100000, monInt(v)))
				}
				if cat.Get(int32(w.id)).IsContainer() {
					for _, in := range it.Kids {
						if in.Name == "inside" {
							w.kids = append(w.kids, wantLoot(in)...)
						} else if in.Name == "item" {
							w.kids = append(w.kids, wantLoot(&referenceElement{Kids: []*referenceElement{in}})...)
						}
					}
				}
				out = append(out, w)
			}
			return out
		}
		var wantL []monLootWant
		for _, lt := range r.kids("loot") {
			wantL = append(wantL, wantLoot(lt)...)
		}
		totals["loot"] += len(wantL)
		{
			raw := 0
			for _, lt := range r.kids("loot") {
				raw += monCountItems(lt)
			}
			if got := monLootTotal(wantL); got != raw {
				discarded[e.File] = raw - got
			}
		}
		monCheckLoot(t, where, mt.Loot, wantL, totals)
	}

	wantTotals := map[string]int{}
	for _, e := range ents {
		r := readEls(t, filepath.Join(refData, "monster", e.File))
		for _, lt := range r.kids("loot") {
			wantTotals["lootall"] += monCountItems(lt)
		}
		for _, s := range r.kids("attacks") {
			wantTotals["attack"] += len(s.kids("attack"))
		}
		for _, s := range r.kids("defenses") {
			wantTotals["defense"] += len(s.kids("defense"))
		}
	}

	if len(discarded) != 1 || discarded["Outlaws/gang member.xml"] != 3 {
		t.Errorf("discarded loot: %v", discarded)
	}
	if totals["lootall"] != wantTotals["lootall"]-3 {
		t.Errorf("loot blocks loaded %d, <item> in the XML %d", totals["lootall"], wantTotals["lootall"])
	}
	if totals["attack"] != wantTotals["attack"] || totals["defense"] != wantTotals["defense"] {
		t.Errorf("attacks/defenses: loaded %d/%d, in the XML %d/%d", totals["attack"], totals["defense"], wantTotals["attack"], wantTotals["defense"])
	}
	t.Logf("checked totals: %v", totals)
}

func monCountItems(n *referenceElement) int {
	c := 0
	for _, k := range n.Kids {
		if k.Name == "item" {
			c++
		}
		c += monCountItems(k)
	}
	return c
}

func monLootTotal(l []monLootWant) int {
	c := 0
	for _, w := range l {
		c += 1 + monLootTotal(w.kids)
	}
	return c
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

type monLootWant struct {
	id     uint16
	count  uint16
	chance uint32
	kids   []monLootWant
}

func monCheckLoot(t *testing.T, where string, got []MonsterLoot, want []monLootWant, totals map[string]int) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: loot with %d blocks, expected %d", where, len(got), len(want))
		return
	}
	for i, w := range want {
		g := got[i]
		totals["lootall"]++
		if len(g.IDs) != 1 || g.IDs[0] != w.id || g.Count != w.count || g.Chance != w.chance || g.SubType != -1 || g.ActionID != -1 || g.UniqueID != -1 || g.Text != "" {
			t.Errorf("%s: loot[%d] = %+v, expected %+v", where, i, g, w)
		}
		monCheckLoot(t, where+" > "+strconv.Itoa(int(w.id)), g.Children, w.kids, totals)
	}
}
