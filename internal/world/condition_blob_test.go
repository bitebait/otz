// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestConditionSaveReleasesRestoredDamage(t *testing.T) {
	s, _ := combatScenario(t, "")
	var now *int64
	poison := storedPoisonBlob(0, 2500, 750)
	shield := activeCondition{ConditionSpec: ConditionSpec{Type: conditionManaShield, ID: enums.CONDITIONID_DEFAULT, Ticks: 5000}}
	opaque := shield.appendBlob(nil)
	opaque = append(opaque[:len(opaque)-1], 22, 1, 0, 0, 0, conditionAttrEnd)
	s.must(func() {
		now = clockAt(s.g, 10_000)
		rec := s.record(1, pos(110, 105, 7))
		blob := append(slices.Clone(poison), opaque...)
		rec.Conditions = shield.appendBlob(append(blob, poison...))
		s.store.add("Alice", rec)
	})
	s.login("Alice", 10)
	s.must(func() {
		p := s.pl("Alice")
		active := p.getCondition(conditionPoison, enums.CONDITIONID_DEFAULT, 42)
		if active == nil || len(p.storedConditions) != 4 || p.storedConditions[0].active != active || p.storedConditions[2].active != active {
			t.Error("both stored poison records must point to the merged condition")
			return
		}
		if want := shield.appendBlob(append(active.appendBlob(nil), opaque...)); !bytes.Equal(p.conditionBlob(), want) {
			t.Error("save must write the merged poison once at its first restored position")
		}
		for _, interval := range []uint32{750, 1250, 501} {
			*now += int64(interval)
			p.tickConditions(interval)
		}
		if len(p.storedConditions) != 2 || !bytes.Equal(p.storedConditions[0].raw, opaque) ||
			p.storedConditions[1].active != p.getCondition(conditionManaShield, enums.CONDITIONID_DEFAULT, 0) {
			t.Error("expired poison records must be dropped before saving")
		}
		if !p.Save(false) {
			t.Error("save failed")
			return
		}
		shield.Ticks -= 2501
		want := shield.appendBlob(slices.Clone(opaque))
		if inFight := p.getCondition(conditionInFight, enums.CONDITIONID_DEFAULT, 0); inFight != nil {
			want = inFight.appendBlob(want)
		}
		rec, ok := s.g.Players.LoadPlayer("Alice", false)
		if !ok || !bytes.Equal(rec.Conditions, want) {
			t.Errorf("saved blob = %x, want %x", rec.Conditions, want)
		}
	})
}

func TestBlobRoundTripNewClasses(t *testing.T) {
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 1000 }
	src := g.newPlayer("Alice", nil)
	attr := ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_DEFAULT, Ticks: 9000}
	attr.Skills = [7]int32{1, 2, 3, 4, 5, 6, 7}
	attr.Stats = [5]int32{10, 20, 30, 40, 50}
	specs := []ConditionSpec{
		attr,
		{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: 540000, HealthGain: 2, HealthTicks: 4000, ManaGain: 3, ManaTicks: 5000},
		{Type: conditionSoul, ID: enums.CONDITIONID_DEFAULT, Ticks: 240000, SoulGain: 1, SoulTicks: 120000},
		{Type: conditionOutfit, ID: enums.CONDITIONID_DEFAULT, Ticks: 7000, Outfits: []enums.Outfit{{LookType: 128, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 3}, {LookTypeEx: 2160}}},
		{Type: conditionHaste, ID: enums.CONDITIONID_DEFAULT, Ticks: 33000, MinA: 0.3, MinB: -24, MaxA: 0.3, MaxB: -24, SpeedDelta: 78, Outfits: []enums.Outfit{{LookType: 267}}},
		{Type: conditionDrunk, ID: enums.CONDITIONID_DEFAULT, Ticks: 60000},
		{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: 30000, SubID: 1},
		{Type: conditionInvisible, ID: enums.CONDITIONID_DEFAULT, Ticks: 8000},
	}
	var want []byte
	for _, sp := range specs {
		a := activeCondition{ConditionSpec: sp}
		want = a.appendBlob(want)
	}
	p := src.toRecord()
	p.Conditions = want
	dst := g.newPlayer("Alice", nil)
	dst.rec = &p
	dst.lastLogout = 1000
	dst.restoreConditions()
	if got := dst.conditionBlob(); !bytes.Equal(got, want) {
		t.Fatalf("blob did not survive round trip:\n got %s\nwant %s", hexSlice(got), hexSlice(want))
	}

}

func TestConditionBlobHeader(t *testing.T) {
	s := newScenario(t, "")
	a := activeCondition{ConditionSpec: ConditionSpec{Type: conditionManaShield, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}}
	b := activeCondition{ConditionSpec: ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}}
	canonical := a.appendBlob(nil)
	reordered := append(slices.Clone(canonical[5:10]), canonical[:5]...)
	reordered = append(reordered, canonical[10:]...)
	reorderedBody := append(slices.Clone(canonical[:5]), canonical[10:15]...)
	reorderedBody = append(reorderedBody, canonical[5:10]...)
	reorderedBody = append(reorderedBody, canonical[15:]...)
	unknown := slices.Clone(canonical)
	binary.LittleEndian.PutUint32(unknown[1:], 1<<24)
	prefix := (&activeCondition{ConditionSpec: ConditionSpec{Type: conditionPacified, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}}).appendBlob(nil)
	for i, tc := range []struct {
		name  string
		first []byte
		valid bool
	}{
		{"ordem do original", canonical, true},
		{"TYPE e ID invertidos", reordered, false},
		{"ID e TICKS invertidos", reorderedBody, false},
		{"tipo desconhecido", unknown, false},
		{"truncated header", canonical[:20], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("Player%c", 'A'+i)
			rec := s.record(uint32(i+1), pos(105, 105, 7))
			rec.Conditions = append(slices.Clone(prefix), tc.first...)
			if len(tc.first) >= 25 {
				rec.Conditions = b.appendBlob(rec.Conditions)
			}
			s.store.add(name, rec)
			s.login(name, rec.AccountID)
			s.must(func() {
				p := s.pl(name)
				shield := p.HasCondition(conditionManaShield, 0)
				exhaust := p.HasCondition(conditionExhaust, 0)
				if !p.HasCondition(conditionPacified, 0) || shield != tc.valid || exhaust != tc.valid || !p.Save(false) {
					t.Errorf("login/save: mana shield=%t, exhaustion=%t, expected both %t", shield, exhaust, tc.valid)
				}
				s.g.PlayerLogout(p.id)
			})
			want := prefix
			if tc.valid {
				want = rec.Conditions
			}
			if saved, ok := s.store.LoadPlayer(name, false); !ok || !bytes.Equal(saved.Conditions, want) {
				t.Errorf("save: exited %x, expected %x", saved.Conditions, want)
			}
		})
	}
}

func TestConditionAttributesEOFAndBodyTicks(t *testing.T) {
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 100 }
	a := activeCondition{ConditionSpec: ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}}
	a.Skills[0] = -9
	full := a.appendBlob(nil)
	for _, tc := range []struct {
		name  string
		blob  []byte
		ticks int32
	}{
		{"EOF", full[:30], 1000},
		{"TICKS no corpo", append(append(slices.Clone(full[:25]), 3, 0xd0, 0x07, 0, 0), append(slices.Clone(full[25:30]), conditionAttrEnd)...), 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := g.newPlayer("Alice", nil)
			rec := p.toRecord()
			rec.Conditions, p.rec = tc.blob, &rec
			p.restoreConditions()
			if p.varSkills != a.Skills || p.varStats != a.Stats || len(p.conditions) != 1 || p.conditions[0].Ticks != tc.ticks {
				t.Fatalf("deltas skills=%v stats=%v, conditions=%v; expected skill −9 and %d ms", p.varSkills, p.varStats, p.conditions, tc.ticks)
			}
			want := a
			want.Ticks = tc.ticks
			if got := p.conditionBlob(); !bytes.Equal(got, want.appendBlob(nil)) {
				t.Errorf("save exited %x", got)
			}
		})
	}
}

func TestConditionBlobAttributeVectors(t *testing.T) {
	g := NewGame(nil, nil)
	a := activeCondition{ConditionSpec: ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}}
	a.Skills[enums.SKILL_FIST] = 9
	a.Stats[enums.STAT_MAXHEALTH] = 11
	following := activeCondition{ConditionSpec: ConditionSpec{Type: conditionManaShield, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}}
	full := a.appendBlob(nil)
	partial := append(slices.Clone(full[:30]), full[60:65]...)
	partial = append(partial, conditionAttrEnd)
	overflow := func(tag byte) []byte {
		return append(slices.Clone(full[:len(full)-1]), tag, 99, 0, 0, 0, conditionAttrEnd)
	}
	for _, tc := range []struct {
		name string
		raw  []byte
		ok   bool
	}{
		{"parcial", partial, true},
		{"completo", full, true},
		{"skills em excesso", overflow(22), false},
		{"stats em excesso", overflow(23), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := g.newPlayer("Alice", nil)
			rec := p.toRecord()
			rec.Conditions = following.appendBlob(slices.Clone(tc.raw))
			p.rec = &rec
			p.restoreConditions()
			var skills [7]int32
			var stats [5]int32
			want := rec.Conditions
			if tc.ok {
				skills, stats = a.Skills, a.Stats
				want = following.appendBlob(slices.Clone(full))
			}
			if p.varSkills != skills || p.varStats != stats || !p.HasCondition(conditionManaShield, 0) {
				t.Errorf("deltas=%v/%v, expected %v/%v, next condition=%v", p.varSkills, p.varStats, skills, stats, p.HasCondition(conditionManaShield, 0))
			}
			if got := p.conditionBlob(); !bytes.Equal(got, want) {
				t.Errorf("vectors in save: %x, expected %x", got, want)
			}
		})
	}
}

func TestConditionAttributeNegativeTicks(t *testing.T) {
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 5000 }
	for _, ticks := range []int32{-2, -1} {
		p := g.newPlayer("Alice", nil)
		spec := ConditionSpec{Type: conditionAttributes, Ticks: ticks}
		spec.Skills[enums.SKILL_FIST] = 1
		if _, ok := p.addCondition(spec); !ok || p.varSkills[enums.SKILL_FIST] != 1 {
			t.Fatalf("%d ms: new condition did not apply +1", ticks)
		}
		p.tickConditions(100)
		want := int32(0)
		if ticks == -1 {
			want = 1
		}
		if got := p.varSkills[enums.SKILL_FIST]; got != want || len(p.conditions) != int(want) {
			t.Errorf("%d ms: after tick, delta=%d, conditions=%d, expected %d", ticks, got, len(p.conditions), want)
		}
	}
}

func TestRestoresDamageIntervals(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	var now *int64
	var owner uint32
	s.must(func() {
		now = clockAt(s.g, s.g.now())
		owner = s.pl("Alice").id
		rec := s.record(2, pos(111, 105, 7))
		rec.Conditions = storedPoisonBlob(owner, 4660, 750)
		s.store.add("Bob", rec)
	})
	s.login("Bob", 20)
	s.must(func() {
		p := s.pl("Bob")
		a := p.getCondition(conditionPoison, enums.CONDITIONID_DEFAULT, 42)
		if a == nil {
			t.Error("poison with two intervals did not return in login")
			return
		}
		if p.health != 300 || a.Ticks != 2500 || a.end != *now+2500 || a.dmg.owner != owner || !a.dmg.delayed {
			t.Errorf("after login: health=%d ticks=%d deadline=%d owner=%d delayed=%t", p.health, a.Ticks, a.end-*now, a.dmg.owner, a.dmg.delayed)
		}
		*now += 500
		p.tickConditions(500)
		if p.health != 300 {
			t.Errorf("damage before 750 ms missing: health=%d", p.health)
		}
		if !p.Save(false) {
			t.Error("failed save after 500 ms")
			return
		}
		rec, ok := s.g.Players.LoadPlayer("Bob", false)
		if want := storedPoisonBlob(owner, 2000, 250); !ok || !bytes.HasPrefix(rec.Conditions, want) {
			t.Errorf("range save: %x, expected %x", rec.Conditions, want)
		}
		*now += 250
		p.tickConditions(250)
		if got := p.damageMap[owner].total; p.health != 293 || got != 7 {
			t.Errorf("first damage to 750 ms: health=%d, attributed to owner=%d", p.health, got)
		}
		*now += 1249
		p.tickConditions(1249)
		if p.health != 293 {
			t.Errorf("second damage before 1250 ms: health=%d", p.health)
		}
		*now++
		p.tickConditions(1)
		if p.health != 289 || p.damageMap[owner].total != 11 {
			t.Errorf("second damage: health=%d, total assigned=%d", p.health, p.damageMap[owner].total)
		}
	})
}

// Duration and damage use int32 little-endian values. The UID uses uint32.
func storedPoisonBlob(owner, ticks, timeLeft uint32) []byte {
	b := []byte{1, 1, 0, 0, 0, 2, 255, 255, 255, 255, 3}
	b = binary.LittleEndian.AppendUint32(b, ticks)
	b = append(b, 26, 0, 0, 0, 0, 27, 42, 0, 0, 0, 8, 1, 25, 0, 0, 0, 0, 9)
	b = binary.LittleEndian.AppendUint32(b, owner)
	b = binary.LittleEndian.AppendUint32(append(b, 10), timeLeft)
	b = append(b, 249, 255, 255, 255, 232, 3, 0, 0)                           // -7, 1000 ms
	return append(b, 10, 226, 4, 0, 0, 252, 255, 255, 255, 220, 5, 0, 0, 254) // 1250 ms, -4, 1500 ms, END
}

func TestRestoresSignedPeriodDamage(t *testing.T) {
	blob := []byte{
		1, 2, 0, 0, 0, 2, 255, 255, 255, 255, 3, 160, 15, 0, 0,
		26, 0, 0, 0, 0, 27, 0, 0, 0, 0,
		8, 0, 25, 253, 255, 255, 255, 9, 0, 0, 0, 0, 254,
	}
	s := newScenario(t, "")
	rec := s.record(1, pos(111, 105, 7))
	rec.Conditions = blob
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	s.must(func() {
		p := s.pl("Alice")
		a := p.getCondition(conditionFire, enums.CONDITIONID_DEFAULT, 0)
		if a == nil || p.health != 297 {
			t.Errorf("periodic damage -3 immediate login: condition=%v health=%d", a != nil, p.health)
		} else if a.Ticks != 0 || a.dmg.tickInterval != 2000 {
			t.Errorf("C++ constructor: ticks=%d, standard range=%d", a.Ticks, a.dmg.tickInterval)
		}
		p.removeConditions(conditionFire)
		started, ok := p.addCondition(ConditionSpec{
			Type: conditionFire, ID: enums.CONDITIONID_DEFAULT, Ticks: 4000,
			Damage: &DamageSpec{Period: -3, TickInterval: 1000},
		})
		if !ok || started == nil {
			t.Error("failed to create the control condition")
			return
		}
		if got := started.appendBlob(nil); !bytes.Equal(got, blob) {
			t.Errorf("periodic damage save: %x, expected %x", got, blob)
		}
	})
}

func TestStoredConditionBlob(t *testing.T) {
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 0 }
	const (
		ticks = 1200
		subID = 7
		end   = conditionAttrEnd
	)
	header := func(kind, duration uint32) *blob {
		id := enums.CONDITIONID_DEFAULT
		return (&blob{}).u8(1).u32(kind).u8(2).u32(uint32(id)).u8(3).u32(duration).
			u8(26).u32(1).u8(27).u32(subID)
	}
	regen := header(conditionRegeneration, ticks).u8(4).u32(100).u8(5).u32(2).
		u8(6).u32(200).u8(7).u32(3).u8(end).bytes()
	shield := header(conditionManaShield, ticks).u8(end).bytes()
	restore := func(data []byte) *Player {
		p := g.newPlayer("Player", nil)
		p.rec = &persist.PlayerRecord{Conditions: data}
		p.restoreConditions()
		p.restoreConditions()
		return p
	}
	t.Run("all_regeneration_prefixes", func(t *testing.T) {
		for size := range len(regen) {
			t.Run(fmt.Sprint(size), func(t *testing.T) {
				data := regen[:size]
				p := restore(data)
				var want []byte
				// An accepted header makes the remaining incomplete record an opaque tail.
				if size >= len(shield)-1 {
					want = data
				}
				if len(p.conditions) != 0 || !bytes.Equal(p.conditionBlob(), want) {
					t.Fatalf("restored %d active conditions and saved %x, want no active conditions and %x", len(p.conditions), p.conditionBlob(), want)
				}
			})
		}
	})
	t.Run("valid_adjacent_records", func(t *testing.T) {
		data := slices.Concat(regen, shield)
		n, spec, known := readCondition(data)
		if n != len(regen) || !known || spec.Type != conditionRegeneration || spec.ID != enums.CONDITIONID_DEFAULT ||
			spec.Ticks != ticks || spec.SubID != subID || !spec.Buff || spec.HealthTicks != 100 || spec.HealthGain != 2 ||
			spec.ManaTicks != 200 || spec.ManaGain != 3 {
			t.Fatalf("read %d bytes, known = %t, spec = %+v", n, known, spec)
		}
		p := restore(data)
		if len(p.conditions) != 2 || p.conditions[0].Type != conditionRegeneration || p.conditions[1].Type != conditionManaShield ||
			!bytes.Equal(p.conditionBlob(), data) {
			t.Fatalf("restored %d conditions and saved %x, want two conditions and %x", len(p.conditions), p.conditionBlob(), data)
		}
	})
	overlap := header(conditionRegeneration, ticks).u8(5).u32(2).u8(5).u32(3).u8(end).bytes()
	badTag := header(conditionRegeneration, ticks).u8(28, end).bytes()
	badType := header(math.MaxUint32, ticks).u8(end).bytes()
	for _, tc := range []struct {
		name  string
		data  []byte
		saved []byte
	}{
		{"duplicate_scalar_preserved", slices.Concat(overlap, shield), slices.Concat(overlap, shield)},
		{"out_of_range_tag_preserves_tail", slices.Concat(shield, badTag), slices.Concat(shield, badTag)},
		{"out_of_range_type_stops_at_header", slices.Concat(shield, badType, regen), shield},
		{"overlapping_active_conditions_merge", slices.Concat(shield, header(conditionManaShield, 2400).u8(end).bytes()),
			header(conditionManaShield, 2400).u8(end).bytes()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := restore(tc.data)
			if len(p.conditions) != 1 || p.conditions[0].Type != conditionManaShield || !bytes.Equal(p.conditionBlob(), tc.saved) {
				t.Fatalf("restored %d conditions and saved %x, want one mana shield and %x", len(p.conditions), p.conditionBlob(), tc.saved)
			}
		})
	}
}
