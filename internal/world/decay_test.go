// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func TestDecayYieldsBetweenBatches(t *testing.T) {
	catalog := loadItemXMLFixture(t, `<item id="4614" name="shallow water">
		<attribute key="decayTo" value="4608"/>
		<attribute key="duration" value="60"/>
	</item>`)
	g := NewGame(catalog, nil)
	sched := &vsched{}
	g.SetEventScheduler(sched)
	add := func(duration int32) *Item {
		it := mustItem(t, g, 4614, 1)
		it.SetVirtualParent()
		it.SetDuration(duration)
		g.StartDecay(it)
		return it
	}
	first := add(64000)
	for range decayBatchSize - 2 {
		add(16000)
	}
	lastOfFirstBatch := add(16000)
	second := add(48000)
	deferred := add(16000)
	g.lastBucket = 1
	g.cleanup()
	g.lastBucket = 0

	sched.Post(func() {
		if !g.decayPending || g.lastBucket != 1 || lastOfFirstBatch.ext.decayRefs != 0 || deferred.ext.decayRefs != 1 {
			t.Error("the queued task did not run between decay batches")
		}
		add(64000)
		g.cleanup()
	})
	g.checkDecay()
	sched.drain()
	if g.decayPending || deferred.ext.decayRefs != 0 || deferred.Decaying() != DECAYING_FALSE {
		t.Error("the queued remainder did not expire exactly once")
	}
	list := g.decayItems[1]
	if len(list) != 3 || list[0] != first || list[1] != second || first.Duration() != 48000 || second.Duration() != 32000 || list[2].Duration() != 64000 {
		t.Error("the wheel lost bucket order or elapsed time across passes")
	}
	if len(sched.evs) != 1 || sched.evs[0].due != decayInterval {
		t.Error("a continuation changed the next bucket timer")
	}
}

func TestDecayResumesClockAfterBatchPanic(t *testing.T) {
	g := NewGame(nil, nil)
	sched := &vsched{}
	g.SetEventScheduler(sched)
	g.lastBucket = 1
	g.decayPending = true
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the malformed batch did not panic")
			}
		}()
		g.continueDecay(1, nil, []*Item{nil})
	}()
	g.checkDecay()
	if g.lastBucket != 2 || len(sched.evs) != 1 || sched.evs[0].due != decayInterval {
		t.Error("the failed continuation blocked the next rotation")
	}
}

func TestRingOfHealingEquipRegenerationAndDecay(t *testing.T) {
	s, cl := ringScenario(t)
	s.must(func() {
		g := s.g
		now := clockAt(g, 10000)
		alice := s.pl("Alice")
		alice.health, alice.mana = 100, 20
		cl["Alice"].verbose = true
		ring := mustItem(t, g, 2214, 1)
		am := len(cl["Alice"].events())
		g.AddPlayerItem(alice, ring, true, SLOT_RING)
		wantEvents(t, "ring", only(since(cl["Alice"], am), "addinv:", "updinv:", "icons", "stats"),
			[]string{"addinv:9:2214", "stats", "updinv:9:2216:1", "icons:0", "stats", "stats"})
		reg := alice.getCondition(conditionRegeneration, enums.ConditionId(SLOT_RING), 0)
		if reg == nil || reg.HealthGain != 1 || reg.HealthTicks != 1000 || reg.ManaGain != 4 || reg.ManaTicks != 1000 || reg.Ticks != -1 {
			t.Fatalf("ring regeneration: %+v", reg)
		}
		if ring.ID != 2216 || ring.Duration() != 450000 {
			t.Errorf("%d ring with duration %d ms, expected 2216 and 450000 (items.xml:2339, seconds ×1000)", ring.ID, ring.Duration())
		}
		for i := 0; i < 2; i++ {
			*now += 500
			alice.tickConditions(500)
		}
		if alice.health != 101 || alice.mana != 24 {
			t.Errorf("after 1000 ms: %d/%d, expected 101/24", alice.health, alice.mana)
		}
		alice.tile.SetFlag(TILESTATE_PROTECTIONZONE)
		for i := 0; i < 6; i++ {
			*now += 500
			alice.tickConditions(500)
		}
		if alice.health != 101 || alice.mana != 24 {
			t.Errorf("PZ: %d/%d", alice.health, alice.mana)
		}
		alice.tile.ResetFlag(TILESTATE_PROTECTIONZONE)
		*now += 500
		alice.tickConditions(500)
		if alice.health != 102 || alice.mana != 28 {
			t.Errorf("when leaving PZ: %d/%d, expected 102/28", alice.health, alice.mana)
		}
		am = len(cl["Alice"].events())
		g.internalDecayItem(ring)
		wantEvents(t, "expiration", only(since(cl["Alice"], am), "reminv:", "icons", "stats"), []string{"reminv:9", "icons:0", "stats"})
		if alice.getCondition(conditionRegeneration, enums.ConditionId(SLOT_RING), 0) != nil || alice.inventory[SLOT_RING] != nil {
			t.Error("the condition and item should have been removed")
		}
	})
}

func TestFieldDecay(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(113, 105, 7), 4})
	stepHook(s)
	s.do(func() {
		g := s.g
		g.queue = nil
		defer func() { g.queue = s.q }()
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		F := pos(112, 105, 7)
		const k = 7
		T0 := int64(1000*k + 300)
		C0 := int64(1000 * k)
		now := C0
		g.Now = func() int64 { return now }
		g.lastBucket = k % decayBuckets
		now = T0
		g.DoCombat(alice.id, fireFieldCombat(), CombatVariant{Kind: VARIANT_POSITION, Pos: F})
		tile := g.Map.TileAt(F)
		field := tile.FieldItem()
		if field == nil || field.Decaying() != DECAYING_TRUE {
			t.Fatalf("the field should be decaying: %v", field)
		}
		g.cleanup()
		bob := s.pl("Bob")
		bob.tile.removeCreature(&bob.Creature)
		tile.addCreature(&bob.Creature)
		type step struct {
			at   int64
			want uint16
		}
		var transitions []step
		burnedAt1493 := false
		last := field.ID
		cur := field
		for at := C0 + 1000; at <= C0+361000; at += 1000 {
			now = at
			g.lastBucket = int((at/1000 - 1) % decayBuckets)
			g.checkDecay()
			if f := tile.FieldItem(); f != nil && f.ID != last {
				if f.ID == 1493 {
					burnedAt1493 = bob.HasCondition(conditionFire, 0)
				}
				transitions = append(transitions, step{at - C0, f.ID})
				last, cur = f.ID, f
			} else if f == nil && last != 0 {
				transitions = append(transitions, step{at - C0, 0})
				last = 0
				break
			}
		}
		_ = cur
		if bob.health != 290 || !burnedAt1493 {
			t.Errorf("Bob in F: health %d (expected 290, the immediate 10 of 1493), burning at 1493: %v", bob.health, burnedAt1493)
		}
		want := []step{{120000, 1493}, {240000, 1494}, {360000, 0}}
		if fmt.Sprint(transitions) != fmt.Sprint(want) {
			t.Errorf("%v decay, expected %v (C0+120/240/360 s)", transitions, want)
		}
		_ = items.ChangeNone
		_ = strings.Contains
	})
}

func TestDecayRemovesWithoutFalseWarning(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	e.s.do(func() {
		g := e.s.g
		p := g.PlayerByName("Alice")
		splash := mustItem(t, g, 2018, 2)
		bag := mustItem(t, g, 1987, 1)
		nested := mustItem(t, g, 2056, 1)
		worn := mustItem(t, g, 2056, 1)
		cell := pos(111, 105, 7)
		g.Map.TileAt(cell).InternalAddItem(splash)
		for _, it := range []*Item{bag, worn} {
			if rv, _ := g.AddPlayerItem(p, it, false, SLOT_WHEREEVER); rv != enums.RET_NOERROR {
				t.Errorf("placing %d in inventory: %v", it.ID, rv)
				return
			}
		}
		if rv, _ := g.AddContainerItem(bag, nested); rv != enums.RET_NOERROR {
			t.Errorf("torch placement in backpack: %v", rv)
			return
		}
		for _, it := range []*Item{splash, nested, worn} {
			it.SetDuration(1000)
			g.StartDecay(it)
		}
		g.cleanup()
		g.addEvent(time.Second, g.checkDecay)
		e.vs.advance(1999)
		for _, it := range []*Item{splash, nested, worn} {
			if it.IsRemoved() {
				t.Errorf("item %d removed before the maturing bucket", it.ID)
			}
		}
		e.vs.advance(1)
		for _, it := range []*Item{splash, nested, worn} {
			if !it.IsRemoved() {
				t.Errorf("item %d remained active after winning", it.ID)
			}
		}
		if e.logHas("decay: could not remove item") {
			t.Error("successful removal registered decay error")
		}
	})
}

func TestDecayWarnsWhenRemovalFails(t *testing.T) {
	const id = 1
	doc, err := tools.ParseXML("test depot", []byte(`<item name="depot">
		<attribute key="type" value="depot"/>
		<attribute key="decayTo" value="0"/>
		<attribute key="duration" value="1"/>
	</item>`))
	if err != nil {
		t.Fatal(err)
	}
	catalog := &items.Catalog{}
	if warnings := catalog.ParseModItem(doc.Root, 20000+id); len(warnings) != 0 {
		t.Fatal(warnings)
	}

	var logs bytes.Buffer
	g := NewGame(catalog, slog.New(slog.NewTextHandler(&logs, nil)))
	depot := g.CreateItem(id, 1)
	if depot == nil {
		t.Fatal("could not create the depot")
	}
	g.tileOrCreate(pos(110, 105, 7)).InternalAddItem(depot)
	depot.SetDuration(0)
	g.StartDecay(depot)

	want := fmt.Sprintf("level=WARN msg=%q", fmt.Sprintf("decay: could not remove item %d: return value %d", id, enums.RET_NOTPOSSIBLE))
	if !strings.Contains(logs.String(), want) {
		t.Errorf("decay warning: got %q, want %q", logs.String(), want)
	}
}

func TestNestedTorchDecaysAfterRelog(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	s := e.s
	var old *Item
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		old = mustItem(t, g, 2051, 1)
		old.SetDuration(1000)
		giveBackpackWithItems(t, g, p, old)
		g.StartDecay(old)
		if !g.logoutPlayer(p, false, true) {
			t.Error("logout before reloading the backpack failed")
		}
	})
	s.login("Alice", 10)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := p.InventoryItem(SLOT_BACKPACK)
		torch := bag.Contents()[0]
		if torch == old || torch.ID != 2051 || torch.Duration() != 1000 || torch.Decaying() != DECAYING_TRUE {
			t.Errorf("recharged torch: id=%d duration=%d decay=%v", torch.ID, torch.Duration(), torch.Decaying())
			return
		}
		g.cleanup()
		g.addEvent(time.Second, g.checkDecay)
		e.vs.advance(2000)
		if got := bag.Contents()[0].ID; got != 2053 {
			t.Errorf("torch after deadline: ID %d, expected 2053", got)
		}
	})
}

func TestRemoveItemWithScheduledDecay(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	e.s.do(func() {
		g := e.s.g
		at := pos(111, 105, 7)
		torch := mustItem(t, g, 2051, 1) // decayTo=2053
		torch.SetDuration(1000)
		if rv, placed := g.TileAddItem(at, torch); rv != enums.RET_NOERROR || !placed {
			t.Errorf("allotment: %v, %t", rv, placed)
			return
		}
		g.StartDecay(torch)
		g.cleanup()
		if !slices.Contains(g.decayItems[2], torch) {
			t.Error("control: missing torch of the decadey bucket")
			return
		}
		client := e.cl["Alice"]
		client.verbose = true
		if rv := g.RemoveItem(torch, -1); rv != enums.RET_NOERROR {
			t.Errorf("removal: %v", rv)
			return
		}
		g.addEvent(time.Second, g.checkDecay)
		e.vs.advance(2000)
		if !torch.IsRemoved() || torch.ID != 2051 || torch.ext.decayRefs != 0 ||
			torch.Decaying() != DECAYING_FALSE || slices.Contains(g.decayItems[2], torch) ||
			client.count("remtile@111,105,7") != 1 {
			t.Error("decay should release the reference without transforming the removed torch or sending another removal packet")
		}
	})
}
