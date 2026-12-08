// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestTeleportThing(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Alice"].verbose = true
		mark := len(cl["Alice"].events())
		if rv := g.TeleportThing(&bob.Creature, nil, pos(110, 106, 7), false, true); rv != enums.RET_NOERROR || bob.Position() != pos(110, 106, 7) {
			t.Fatalf("creature teleport: %d %v", rv, bob.Position())
		}
		if len(only(since(cl["Alice"], mark), "move:")) != 1 {
			t.Errorf("the viewer should see the movement: %v", since(cl["Alice"], mark))
		}
		it := placeItem(t, g, pos(112, 104, 7), pick(t, g).plain)
		it.setFlag(itemCannotTransform, false)
		if rv := g.TeleportThing(nil, it, alice.Position(), true, true); rv != enums.RET_NOERROR || it.Tile() != alice.tile {
			t.Errorf("item teleport: %d", rv)
		}
		if rv := g.TeleportThing(&alice.Creature, nil, pos(300, 300, 7), true, true); rv != enums.RET_NOTPOSSIBLE {
			t.Errorf("without tile: %d", rv)
		}
	})
}

func TestDoorActionsCheckPermissionAndTransformDoor(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(112, 106, 7), 4})
	wireActions(s)
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice := s.pl("Alice")
		alice.level = 8
		cl["Alice"].verbose = true
		D := pos(112, 105, 7)
		door := placeItem(t, g, D, 1213)
		sprite := door.Type().ClientID
		mark := len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, D, 1, 0, sprite, false)
		got := only(since(cl["Alice"], mark), "remtile", "addtile:", "text:", "cancel:")
		if len(got) != 2 || got[0] != "remtile@112,105,7#1" || got[1][:12] != "addtile:1214" {
			t.Errorf("door exits: %v", got)
		}
		if alice.nextAction != now+450 {
			t.Errorf("nextAction %d, expected %d", alice.nextAction, now+450)
		}
		open := g.Map.TileAt(D).TopTopItem()
		if open == nil || open.ID != 1214 {
			t.Fatalf("the door should be open: %v", open)
		}
		mark = len(cl["Alice"].events())
		now += 100
		g.PlayerUseItem(alice.id, D, 1, 0, open.Type().ClientID, false)
		if got := only(since(cl["Alice"], mark), "text:", "cancel:", "remtile", "addtile:"); len(got) != 0 {
			t.Errorf("using the item before the cooldown ends should emit no events: %v", got)
		}
		if alice.actionTask == 0 || alice.nextActionTime() != 350 {
			t.Errorf("%d task, wait %d (expected 350 ms)", alice.actionTask, alice.nextActionTime())
		}
		now += 1000
	})
	s.waitFor("the door closes in rescheduling", 3*time.Second, func() bool {
		var closed bool
		s.do(func() {
			closed = s.g.Map.TileAt(pos(112, 105, 7)).TopDownItem() != nil && s.g.Map.TileAt(pos(112, 105, 7)).TopDownItem().ID == 1213
		})
		return closed
	})
}

func TestDoorActionWalksIntoRangeAndReportsBlockedRoute(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(112, 107, 7), 4}, cfx{"Bob", pos(112, 125, 7), 4})
	wireActions(s)
	var sprite uint16
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		D := pos(112, 105, 7)
		door := placeItem(t, g, D, 1213)
		sprite = door.Type().ClientID
		g.PlayerUseItem(alice.id, D, 1, 0, sprite, false)
		if alice.walkTask == nil || alice.walkTask.delay != 400*time.Millisecond {
			t.Fatalf("walkTask: %+v", alice.walkTask)
		}
		mark := len(cl["Bob"].events())
		g.PlayerUseItem(bob.id, D, 1, 0, sprite, false)
		cancel, _ := CancelMessage(enums.RET_THEREISNOWAY)
		if got := only(since(cl["Bob"], mark), "cancel:"); len(got) != 1 || got[0] != "cancel:"+cancel {
			t.Errorf("Bob: %v", got)
		}
		if bob.walkTask != nil {
			t.Error("no path does not save task")
		}
	})
	s.waitFor("the door opens after the walk", 6*time.Second, func() bool {
		var opened bool
		s.do(func() {
			top := s.g.Map.TileAt(pos(112, 105, 7)).TopTopItem()
			opened = top != nil && top.ID == 1214
		})
		return opened
	})
}

func TestHotkeyUsesTypePlural(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		coin := mustItem(t, g, 2148, 2)
		coin.Attributes().SetString("name", "moeda")
		coin.Attributes().SetString("pluralname", "moedas")
		if rv, _ := g.AddPlayerItem(p, coin, false, SLOT_LEFT); rv != enums.RET_NOERROR {
			t.Errorf("equip coins: %v", rv)
			return
		}
		g.showHotkeyUseMessage(p, coin)
		coin.SetItemCount(1)
		g.showHotkeyUseMessage(p, coin)
		for _, message := range []string{"Using one of 2 gold coins...", "Using the last gold coin..."} {
			event := fmt.Sprintf("text:%#x:%s", int32(enums.MSG_INFO_DESCR), message)
			if !slices.Contains(clients["Alice"].events(), event) {
				t.Errorf("missed %q", event)
			}
		}
	})
}

func TestActionsRefusals(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(112, 106, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		g.Scripts = nil
		D := pos(112, 105, 7)
		door := placeItem(t, g, D, 1213)
		text := func(rv enums.ReturnValue) string { s, _ := CancelMessage(rv); return "cancel:" + s }
		mark := len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, D, 1, 0, door.Type().ClientID, false)
		if got := only(since(cl["Alice"], mark), "cancel:"); len(got) != 1 || got[0] != text(enums.RET_CANNOTUSETHISOBJECT) {
			t.Errorf("without Scripts: %v", got)
		}
		mark = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, pos(112, 99, 6), 1, 0, 100, false)
		if got := only(since(cl["Alice"], mark), "cancel:"); len(got) != 1 || got[0] != text(enums.RET_NOTPOSSIBLE) {
			t.Errorf("without tile: %v", got)
		}
		g.Config, _ = g.Config.WithBool(config.AimbotHotkeyEnabled, false)
		mark = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, position.Position{X: 0xFFFF}, 0, 0, door.Type().ClientID, true)
		if got := since(cl["Alice"], mark); len(got) != 0 {
			t.Errorf("hotkey off: %v", got)
		}
		if rv := g.CanUse(alice.id, pos(112, 105, 8)); rv != enums.RET_FIRSTGODOWNSTAIRS {
			t.Errorf("CanUse below: %d", rv)
		}
		if rv := g.CanUse(alice.id, pos(112, 99, 7)); rv != enums.RET_TOOFARAWAY {
			t.Errorf("CanUse Far: %d", rv)
		}
		if rv := g.CanUseFar(alice.id, pos(119, 101, 7), true); rv != enums.RET_NOERROR {
			t.Errorf("CanUseFar at limit 7×5: %d", rv)
		}
		if rv := g.CanUseFar(alice.id, pos(112, 90, 7), true); rv != enums.RET_TOOFARAWAY {
			t.Errorf("CanUseFar out of 7×5: %d", rv)
		}
	})
}

func TestLeverActionsDispatchByItemActionAndUniqueID(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(112, 106, 7), 4})
	wireActions(s)
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		D := pos(112, 105, 7)
		lever := placeItem(t, g, D, 1945)
		mark := len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, D, 1, 0, lever.Type().ClientID, false)
		wantEvents(t, "lever", only(since(cl["Alice"], mark), "updtile:", "remtile", "addtile:"), []string{"updtile:1946@112,105,7#1:1"})
		if lever.ID != 1946 {
			t.Fatalf("the lever is %d", lever.ID)
		}
		now += 600
		mark = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, D, 1, 0, lever.Type().ClientID, false)
		wantEvents(t, "back lever", only(since(cl["Alice"], mark), "updtile:"), []string{"updtile:1945@112,105,7#1:1"})
	})
}

func TestWalkTaskLifecycle(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		alice := s.pl("Alice")
		ran := false
		task := func() *walkTask { return &walkTask{delay: 400 * time.Millisecond, fn: func() { ran = true }} }
		alice.setNextWalkActionTask(task())
		mark := len(cl["Alice"].events())
		alice.onWalkAborted()
		if alice.walkTask != nil || !cl["Alice"].has("cancelwalk") || len(since(cl["Alice"], mark)) != 1 {
			t.Errorf("abort: %v %v", alice.walkTask, since(cl["Alice"], mark))
		}
		alice.setNextWalkActionTask(task())
		alice.onWalkComplete()
		if alice.walkTask != nil || alice.walkTaskEvent == 0 {
			t.Fatalf("complete: %v %d", alice.walkTask, alice.walkTaskEvent)
		}
		alice.setNextWalkActionTask(nil)
		if alice.walkTaskEvent != 0 || ran {
			t.Error("the saved task should be cancelled")
		}
	})
}

func TestOutfitAndActionTiming(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		before := p.defaultOutfit
		valid := before
		valid.LookHead = (before.LookHead + 1) % 133
		g.PlayerChangeOutfit(p.id, valid)
		if p.defaultOutfit != before {
			t.Error("unsolicited outfit change was accepted")
		}
		g.PlayerRequestOutfit(p.id)
		badType, badAddon := valid, valid
		badType.LookType = math.MaxUint16
		badAddon.LookAddons = 0x80
		for _, outfit := range []enums.Outfit{badType, badAddon} {
			g.PlayerChangeOutfit(p.id, outfit)
			if p.defaultOutfit != before || p.currentOutfit != before || !p.requestedOutfit {
				t.Errorf("invalid outfit changed state: %+v", outfit)
			}
		}
		g.PlayerChangeOutfit(p.id, valid)
		if p.defaultOutfit != valid || p.currentOutfit != valid || p.requestedOutfit {
			t.Error("valid outfit did not apply exactly once")
		}
		cl := e.cl["Alice"]
		start := mark(cl)
		g.PlayerRequestOutfit(p.id)
		wait, _ := CancelMessage(enums.RET_YOUHAVETOWAIT)
		if got := only(since(cl, start), "cancel:"); !slices.Equal(got, []string{cancelText(wait)}) {
			t.Errorf("outfit exhaust response = %v", got)
		}

		p.baseSpeed, p.varSpeed = 200, 0
		slow := p.stepDuration()
		p.baseSpeed = 400
		fast := p.stepDuration()
		if fast <= 1 || slow != 2*fast {
			t.Errorf("doubling speed yielded step durations %d and %d", slow, fast)
			return
		}
		p.nextAction = g.now() + int64(fast)
		if p.canDoAction() {
			t.Error("action was ready before the deadline")
		}
		e.vs.advance(int64(fast - 1))
		if p.canDoAction() {
			t.Error("action was ready one millisecond before the deadline")
		}
		e.vs.advance(1)
		if !p.canDoAction() {
			t.Error("action stayed exhausted at the deadline")
		}

		from := p.Position()
		g.PlayerAutoWalk(p.id, []position.Direction{position.NORTH, position.NORTH})
		for _, to := range []position.Position{pos(110, 104, 7), pos(110, 103, 7)} {
			e.vs.advance(int64(fast - 1))
			if p.Position() != from {
				t.Error("walk completed before the deadline")
			}
			e.vs.advance(1)
			if p.Position() != to {
				t.Errorf("walk at the deadline: position=%v, want %v", p.Position(), to)
			}
			from = to
		}
	})
}

func TestMoveAndUseWithSpatialBoundaries(t *testing.T) {
	s, cl := moveScenario(t)
	wallID := find(t, s.g, "projectile-blocking wall", func(it *items.ItemType) bool {
		return !it.IsGroundTile() && it.BlockSolid && it.BlockProjectile
	})
	runeID := find(t, s.g, "usable rune", func(it *items.ItemType) bool { return it.Useable && it.Pickupable })
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 10_000)
		wall := placeItem(t, g, pos(110, 106, 7), wallID)
		blocked, above, clear := pos(110, 107, 7), pos(110, 105, 6), pos(110, 103, 7)
		s.tile(above.X, above.Y, above.Z, g.Map.TileAt(p.Position()).ground.ID)
		item := equip(t, g, p, SLOT_LEFT, 2376, 1)
		from, sprite := slotPos(SLOT_LEFT), item.Type().ClientID
		onOtherFloor := placeItem(t, g, above, item.ID)
		rune := equip(t, g, p, SLOT_AMMO, runeID, 1)
		s.scripts.canUseItem = func(p *Player, _ *Item, to position.Position) enums.ReturnValue {
			return g.CanUseFar(p.id, to, true)
		}
		uses := 0
		s.scripts.hasAction = func(it *Item) bool { return it == rune }
		s.scripts.useItemEx = func(_ *Player, it *Item, _, to position.PositionEx, _ bool, _ uint32) enums.ReturnValue {
			if it != rune || to.Position != blocked {
				t.Errorf("use dispatched with unexpected item or target: %v", to)
			}
			uses++
			return enums.RET_NOERROR
		}
		use := func(to position.Position) {
			g.PlayerUseItemEx(p.id, slotPos(SLOT_AMMO), 0, rune.Type().ClientID, to, 0, 0, false)
		}
		checkCancel := func(want enums.ReturnValue, run func()) {
			t.Helper()
			start := mark(cl["Alice"])
			run()
			msg, _ := CancelMessage(want)
			if got := only(since(cl["Alice"], start), "cancel:"); !slices.Equal(got, []string{cancelText(msg)}) {
				t.Errorf("cancel = %v, want %q", got, msg)
			}
		}
		checkCancel(enums.RET_CANNOTTHROW, func() { g.PlayerMoveThing(p.id, from, sprite, 0, blocked, 1) })
		checkCancel(enums.RET_FIRSTGOUPSTAIRS, func() { g.PlayerMoveThing(p.id, above, sprite, 1, clear, 1) })
		checkCancel(enums.RET_NOTPOSSIBLE, func() { g.PlayerMoveThing(p.id, from, math.MaxUint16, 0, clear, 1) })
		checkCancel(enums.RET_NOTPOSSIBLE, func() { g.PlayerMoveThing(p.id, from, sprite, 0, pos(110, 105, 16), 1) })
		checkCancel(enums.RET_CANNOTTHROW, func() { use(blocked) })
		checkCancel(enums.RET_FIRSTGOUPSTAIRS, func() { use(above) })
		badItem, badCreature := g.InternalGetThing(p.id, above, math.MaxInt32)
		if g.CreateItem(math.MaxUint16, 1) != nil || badItem != nil || badCreature != nil ||
			uses != 0 || p.inventory[SLOT_LEFT] != item || onOtherFloor.Position() != above ||
			len(g.Map.TileAt(clear).Items()) != 0 || len(g.Map.TileAt(blocked).Items()) != 0 {
			t.Error("invalid spatial request resolved a target or changed ownership")
		}
		g.internalRemoveItem(wall, -1)
		g.PlayerMoveThing(p.id, from, sprite, 0, blocked, 1)
		use(blocked)
		if p.inventory[SLOT_LEFT] != nil || !slices.Equal(g.Map.TileAt(blocked).Items(), []*Item{item}) || uses != 1 {
			t.Errorf("clear line did not move and use one item: uses=%d", uses)
		}
	})
}

func TestPlayerTaskCanceledAfterQueueDelivery(t *testing.T) {
	const delay = 400 * time.Millisecond
	for _, task := range []struct {
		name     string
		schedule func(*Player, func())
		cancel   func(*Player)
		eventID  func(*Player) dispatch.EventID
	}{
		{
			name:     "action",
			schedule: func(p *Player, f func()) { p.setActionTask(delay, f) },
			cancel:   func(p *Player) { p.setNextActionTask(0) },
			eventID:  func(p *Player) dispatch.EventID { return p.actionTask },
		},
		{
			name: "walk",
			schedule: func(p *Player, f func()) {
				p.setNextWalkActionTask(&walkTask{delay: delay, fn: f})
				p.onWalkComplete()
			},
			cancel:  func(p *Player) { p.setNextWalkActionTask(nil) },
			eventID: func(p *Player) dispatch.EventID { return p.walkTaskEvent },
		},
	} {
		t.Run(task.name, func(t *testing.T) {
			v := &vsched{}
			p := &Player{Creature: Creature{g: &Game{sched: v}}}
			deliverBehind := func(before func()) {
				task.schedule(p, func() { t.Error("stale task ran") })
				if len(v.evs) != 1 {
					t.Fatalf("scheduled events = %d, want 1", len(v.evs))
				}
				event := v.evs[0]
				v.evs = v.evs[1:]
				v.now = event.due
				v.Post(before)
				v.Post(event.fn)
				v.drain()
			}

			deliverBehind(func() { task.cancel(p) })
			if id := task.eventID(p); id != 0 {
				t.Fatalf("event ID after cancellation = %d, want 0", id)
			}

			runs := 0
			deliverBehind(func() {
				task.schedule(p, func() {
					if id := task.eventID(p); id != 0 {
						t.Errorf("event ID inside replacement = %d, want 0", id)
					}
					runs++
				})
			})
			if runs != 0 {
				t.Fatalf("replacement ran before its delay: %d", runs)
			}
			v.advance(2 * delay.Milliseconds())
			if runs != 1 {
				t.Errorf("replacement runs = %d, want 1", runs)
			}
		})
	}
}
