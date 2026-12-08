// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestOutfitStatsFloat32(t *testing.T) {
	s, _ := moveScenario(t)
	catalog := loadOutfitTestCatalog(t)
	s.must(func() {
		p := s.pl("Alice")
		s.g.Outfits = catalog
		p.defaultOutfit.LookAddons = 1
		p.manaMax = 16_777_219
		if !p.applyOutfitAttributes(1, false) {
			t.Error("Outfit 1 not applied")
			return
		}
		mustEq(t, "delta de mana do outfit", p.varStats[enums.STAT_MAXMANA], 8_388_605)
		mustEq(t, "max mana with the outfit", p.MaxMana(), 25_165_824)
		if !p.applyOutfitAttributes(1, true) {
			t.Error("outfit 1 not removed")
			return
		}
		mustEq(t, "max mana after removing the outfit", p.MaxMana(), 16_777_219)
	})
}

func TestOutfitStorageShift(t *testing.T) {
	file := filepath.Join(t.TempDir(), "outfits.xml")
	xml := "<outfits>" +
		"<outfit id=\"7\" default=\"no\"><list gender=\"1\" lookType=\"128\"/></outfit>" +
		"<outfit id=\"-32767\" default=\"no\"><list gender=\"1\" lookType=\"-32767\"/></outfit>" +
		"<outfit id=\"32769\" default=\"no\"><list gender=\"1\" lookType=\"32769\"/></outfit>" +
		"</outfits>"
	if err := os.WriteFile(file, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	outfits, warnings, err := datapack.LoadOutfits(file)
	if err != nil || len(warnings) != 0 || outfits.Len() != 3 {
		t.Fatalf("fixture: catalog did not load three outfits: %v %v", err, warnings)
	}

	for _, tc := range []struct {
		name  string
		key   uint32
		value string
		want  uint32
	}{
		{"looktype negativo", storageOutfitsStart + 1, "-2147418111", 0xffff8001},
		{"id negativo", storageOutfitsIDStart + 1, "-2147418111", 0xffff8001},
		{"looktype positivo", storageOutfitsStart + 1, "8388609", 7},
		{"id positivo", storageOutfitsIDStart + 1, "458753", 7},
		{"invalid addons for the look type", storageOutfitsStart + 1, "8388612", 0},
		{"invalid addons by id", storageOutfitsIDStart + 1, "458756", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &Game{Outfits: outfits}
			p := &Player{sex: 1}
			p.g, p.player = g, p
			p.storage = make(map[uint32]string)
			accepted := p.SetStorage(tc.key, tc.value)
			if tc.want == 0 {
				if accepted || len(p.outfits) != 0 {
					t.Error("invalid addons accepted")
				}
			} else if !accepted || len(p.outfits) != 1 || p.outfits[tc.want].Addons != 1 {
				_, wrong := p.outfits[0x8001]
				t.Errorf("wanted acquire 0 x %08x with addon 1, accepted=%t, acquired 0x8001=%t", tc.want, accepted, wrong)
			}
			if _, stored := p.storage[tc.key]; stored {
				t.Error("the special key was inserted in the ordinary storage")
			}
			if !p.SetStorage(314, tc.value) || p.storage[314] != tc.value {
				t.Error("ordinary storage control failed")
			}
		})
	}
}

func TestRemoveOutfitStorageAfterRelog(t *testing.T) {
	s := newScenario(t, "")
	path := filepath.Join(t.TempDir(), "outfits.xml")
	const xml = `<outfits>
		<outfit id="1"><list gender="1" looktype="128" addons="1"/></outfit>
		<outfit id="2" default="no"><list gender="1" looktype="129"/></outfit>
	</outfits>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	outfits, _, err := datapack.LoadOutfits(path)
	if err != nil {
		t.Fatal(err)
	}
	s.do(func() { s.g.Outfits = outfits })
	rec := s.record(1, position.New(110, 105, 7))
	rec.Sex = 1
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	s.do(func() {
		p := s.g.PlayerByName("Alice")
		mustEq(t, "acrescenta addon", p.addOutfit(1, 2), true)
		mustEq(t, "concede outfit extra", p.addOutfit(2, 0), true)
		p.SetStorage(5, "17")
		mustEq(t, "save anterior", p.savePlayerRec(false, false), true)
		mustEq(t, "storage gerado no save anterior", len(s.store.players[1].Storage), 3)
		mustEq(t, "remove addon", p.RemoveOutfit(1, 2), true)
		mustEq(t, "remove outfit inteiro", p.RemoveOutfit(2, 0xFF), true)
		mustEq(t, "remove missing", p.RemoveOutfit(2, 0xFF), false)
		mustEq(t, "no addon before logout", p.canWearOutfit(1, 2), false)
		mustEq(t, "no outfit before logout", p.canWearOutfit(2, 0), false)
		s.g.PlayerLogout(p.ID())
	})

	s.login("Alice", 10)
	s.do(func() {
		p := s.g.PlayerByName("Alice")
		mustEq(t, "default addon after relogin", p.canWearOutfit(1, 1), true)
		mustEq(t, "addon removed after relogin", p.canWearOutfit(1, 2), false)
		mustEq(t, "outfit removed after relogin", p.canWearOutfit(2, 0), false)
		mustEq(t, "shared storage after relogin", p.storage[5], "17")
	})
}

func TestOutfitSexAndStorage(t *testing.T) {
	var xml strings.Builder
	xml.WriteString(`<outfits><outfit id="1" default="no"><list gender="0" lookType="128" requirement="none" speed="12"/><list gender="1" lookType="129" requirement="none" speed="27"/></outfit>`)
	for id := 2; id <= storageOutfitsIDSize; id++ {
		fmt.Fprintf(&xml, `<outfit id="%d" default="no"><list gender="0" lookType="%d"/></outfit>`, id, 300+id)
	}
	xml.WriteString("</outfits>")
	path := filepath.Join(t.TempDir(), "outfits.xml")
	if err := os.WriteFile(path, []byte(xml.String()), 0600); err != nil {
		t.Fatal(err)
	}
	outfits, warnings, err := datapack.LoadOutfits(path)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("outfits: %v %v", err, warnings)
	}
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		s.g.Outfits = outfits
		p := s.pl("Alice")
		p.setSex(0)
		p.defaultOutfit.LookType, p.defaultOutfit.LookAddons = 128, 0
		initialSpeed := p.varSpeed
		p.updateOutfitAttributes()
		if !p.outfitAttributes || p.varSpeed != initialSpeed+12 {
			t.Error("fixture did not apply the original bonus")
		}
		p.setSex(1)
		if !p.outfitAttributes || p.varSpeed != initialSpeed+27 {
			t.Errorf("sex change left %d speed bonus, expected %d", p.varSpeed, initialSpeed+27)
		}
		p.setSex(2)
		if p.outfitAttributes || p.varSpeed != initialSpeed {
			t.Error("sex without compatible outfit kept attributes")
		}
		p.setSex(0)
		if !p.outfitAttributes || p.varSpeed != initialSpeed+12 {
			t.Error("return to compatible sex did not reapply attributes")
		}
		p.outfits = nil
		for id := uint32(1); id <= storageOutfitsIDSize; id++ {
			p.addOutfit(id, 1)
		}
		p.generateReservedStorage()
		newKey, legacyKey := uint32(storageOutfitsIDStart), uint32(storageOutfitsIDStart+storageOutfitsIDSize)
		last := p.storage[newKey]
		if last != fmt.Sprint(storageOutfitsIDSize<<16|1) || p.storage[legacyKey] != "" {
			t.Errorf("last outfit saved in the wrong track: current=%q, legacy=%q", last, p.storage[legacyKey])
		}
		reloaded := &Player{sex: 0}
		reloaded.g, reloaded.player = s.g, reloaded
		for key := newKey; key < legacyKey; key++ {
			if !reloaded.SetStorage(key, p.storage[key]) {
				t.Errorf("%d key did not carry", key)
			}
		}
		if len(reloaded.outfits) != storageOutfitsIDSize {
			t.Errorf("recarregou %d outfits", len(reloaded.outfits))
		}
		delete(reloaded.outfits, storageOutfitsIDSize)
		if !reloaded.SetStorage(legacyKey, last) || reloaded.outfits[storageOutfitsIDSize].Addons != 1 {
			t.Error("last outfit saved by previous version did not load")
		}
	})
}

func loadOutfitTestCatalog(t *testing.T) *datapack.Outfits {
	t.Helper()
	const xml = `<outfits>
<outfit id="1"><list gender="1" lookType="128" addons="3" requirement="first"
    speed="35" invisible="true" manaShield="true" healthGain="7" healthTicks="1500" manaGain="3">
    <skills sword="5" swordPercent="120"/>
    <stats maxHealth="20" maxHealthPercent="125" maxMana="-5" maxManaPercent="150" magLevel="2" magLevelPercent="150"/>
    <suppress fire="true"/>
</list></outfit>
<outfit id="2"><list gender="1" lookType="129" addons="3" requirement="any" speed="-8"/></outfit>
</outfits>`
	path := filepath.Join(t.TempDir(), "outfits.xml")
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, _, err := datapack.LoadOutfits(path)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestApplyAndRemoveOutfitAttributes(t *testing.T) {
	s := newScenario(t, "")
	catalog := loadOutfitTestCatalog(t)
	s.store.add("Alice", s.record(1, pos(110, 105, 7)))
	s.login("Alice", 10)
	s.do(func() {
		p := s.pl("Alice")
		s.g.Outfits = catalog
		p.conditionSuppressions = conditionPoison
		p.addCondition(ConditionSpec{Type: conditionManaShield, ID: enums.CONDITIONID_RING, Ticks: -1})
		if p.applyOutfitAttributes(1, false) || p.applyOutfitAttributes(2, false) {
			t.Error("zero addons must fail in first and any requirements")
		}
		p.defaultOutfit.LookAddons = 1
		if p.applyOutfitAttributes(999, false) || !p.applyOutfitAttributes(1, false) {
			t.Error("ID missing must fail and first must accept addon 1")
		}
		mustEq(t, "velocidade adicional", p.varSpeed, 35)
		mustEq(t, "sword with modifiers", p.skillLevel(enums.SKILL_SWORD), 78)
		mustEq(t, "max health with modifiers", p.maxHealth(), 520)
		mustEq(t, "max mana with modifiers", p.maxMana(), 85)
		mustEq(t, "magic level with modifiers", p.MagicLevel(), 5)
		mustEq(t, "suppressions applied", p.conditionSuppressions, conditionPoison|conditionFire)
		for _, kind := range []uint32{conditionInvisible, conditionManaShield, conditionRegeneration} {
			if a := p.getCondition(kind, enums.CONDITIONID_OUTFIT, 0); a == nil || a.Ticks != -1 {
				t.Errorf("Permanent condition of outfit %d absent", kind)
			}
		}
		p.tickConditions(1000)
		mustEq(t, "vida antes de 1500 ms", p.health, 300)
		mustEq(t, "mana over the default 1000 ms period", p.mana, 53)
		p.tickConditions(500)
		mustEq(t, "vida aos 1500 ms", p.health, 307)
		mustEq(t, "mana before the second period", p.mana, 53)

		if !p.applyOutfitAttributes(1, true) {
			t.Error("deletion of the attributes from the previous outfit failed")
		}
		mustEq(t, "extra speed after removal", p.varSpeed, 0)
		// Recompute the percent bonus against the current skill after removing the fixed bonus.
		mustEq(t, "sword after removing 5 and truncating 20% of 73", p.skillLevel(enums.SKILL_SWORD), 59)
		mustEq(t, "max health after removal", p.maxHealth(), 400)
		mustEq(t, "max mana after removal", p.maxMana(), 60)
		mustEq(t, "magic level after removal", p.MagicLevel(), 2)
		mustEq(t, "suppressions remaining", p.conditionSuppressions, conditionPoison)
		for _, kind := range []uint32{conditionInvisible, conditionManaShield, conditionRegeneration} {
			if p.getCondition(kind, enums.CONDITIONID_OUTFIT, 0) != nil {
				t.Errorf("Outfit condition %d left after removing", kind)
			}
		}
		if p.getCondition(conditionManaShield, enums.CONDITIONID_RING, 0) == nil {
			t.Error("removed the mana shield from equipment")
		}

		p.defaultOutfit.LookAddons = 2
		if !p.applyOutfitAttributes(2, false) {
			t.Error("Any should accept addon 2")
		}
		mustEq(t, "modificador negativo de velocidade", p.varSpeed, -8)
	})
}

func TestOutfitChangeAndIllusion(t *testing.T) {
	s := newScenario(t, "")
	s.g.Outfits = loadOutfitTestCatalog(t)
	rec := s.record(1, pos(110, 105, 7))
	rec.LookAddons = 1
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	s.do(func() {
		p := s.pl("Alice")
		if !p.outfitAttributes {
			t.Error("default output with addon 1 without attributes in login")
		}
		mustEq(t, "velocidade no login", p.varSpeed, 35)
		mustEq(t, "skill no login", p.skillLevel(enums.SKILL_SWORD), 78)

		next := enums.Outfit{LookType: 129, LookAddons: 2}
		s.g.PlayerChangeOutfit(p.id, next)
		mustEq(t, "appearance after a change with no request", p.defaultOutfit.LookType, 128)
		mustEq(t, "speed after a rejected change", p.varSpeed, 35)

		p.SetRequestedOutfit(true)
		s.g.PlayerChangeOutfit(p.id, next)
		mustEq(t, "appearance after a valid change", p.currentOutfit, next)
		mustEq(t, "velocidade do novo outfit", p.varSpeed, -8)
		mustEq(t, "skill after the change", p.skillLevel(enums.SKILL_SWORD), 59)
		if p.RequestedOutfit() || !p.outfitAttributes || p.HasCondition(conditionInvisible, 0) {
			t.Error("valid exchange did not consume request, did not apply new attributes or maintained old invisibility")
		}

		illusion := enums.Outfit{LookType: 130}
		if _, ok := p.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_DEFAULT, SubID: 1,
			Ticks: 1000, Outfits: []enums.Outfit{illusion}}); !ok {
			t.Error("illusion should be applied")
			return
		}
		mustEq(t, "illusion keeps the default outfit speed", p.varSpeed, -8)
		next.LookAddons = 0
		s.g.ChangeOutfit(&p.Creature, next)
		mustEq(t, "a Lua change under an illusion changes the default outfit", p.defaultOutfit, next)
		mustEq(t, "a Lua change keeps the visible illusion", p.currentOutfit, illusion)
		mustEq(t, "loses the old bonus when the new outfit does not satisfy any", p.varSpeed, 0)
		if p.outfitAttributes {
			t.Error("any does not accept zero addons")
		}
	})
}
