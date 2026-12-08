// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestXMLMovementScriptsEquipAndApplyFire860(t *testing.T) {
	const (
		centerX = 20000
		centerY = 20000
		baseHit = 100
		feet    = int(world.SLOT_FEET)
	)
	center := position.New(centerX, centerY, 7)
	boots := []struct {
		name   string
		id     uint16
		at     position.Position
		damage uint16
	}{
		{"terra", 7886, position.New(centerX-1, centerY, 7), 105},
		{"magma", 7891, position.New(centerX+1, centerY, 7), 95},
	}
	regs := bootsMoveEventRegistrations(t, boots[0].id, boots[1].id)
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			if s.Game.Map.TileAt(center) != nil || loadScriptTestGround(s.Game, center, 0) != nil {
				return nil
			}
			for _, boot := range boots {
				if s.Game.Map.TileAt(boot.at) != nil || loadScriptTestGround(s.Game, boot.at, boot.id) != nil {
					return nil
				}
			}
			return []gameTestCharacter{{pos: center, voc: 1, level: 8, hp: 1000, mana: 50}}
		},
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, "UPDATE players SET healthmax=1000 WHERE id=11")
		},
	})
	alice := w.clients["Alice"]
	if alice.V.Stats.Health != 1000 || alice.V.Inventory[feet] != nil {
		t.Fatalf("initial fixture: HP=%d, feet=%v", alice.V.Stats.Health, alice.V.Inventory[feet])
	}

	var trace []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "movements" && call.TimerID == 0 {
				trace = append(trace, call)
			}
		})
	})
	move := func(t *testing.T, send func() error, pred func(testclient.Event) bool,
		reg script.AuditRegistration, pairs int, result bool,
	) {
		t.Helper()
		w.onQueue(func(*world.Game) { trace = nil })
		if err := send(); err != nil {
			t.Fatal(err)
		}
		if _, err := alice.Wait(pred, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		// 0xAB closes the window after 0x78 publishes inventory and tile changes on the queue.
		if err := alice.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := alice.WaitOp(0xAB, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, trace = trace, nil })
		if len(calls) != 2*pairs {
			t.Fatalf("XML:%d [%d]: expected %d pairs, received %d events: %+v", reg.XMLLine, reg.XMLIndex, pairs, len(calls), calls)
		}
		var previous uint64
		for i := 0; i < len(calls); i += 2 {
			checkScriptCallEnterExit(t, calls[i:i+2], reg, result)
			if calls[i].ID <= previous {
				t.Fatalf("XML:%d: Repeated dispatch identity: %d", reg.XMLLine, calls[i].ID)
			}
			previous = calls[i].ID
		}
	}
	hit := func(t *testing.T, want uint16) {
		t.Helper()
		before := alice.V.Stats.Health
		var applied bool
		w.onQueue(func(g *world.Game) {
			params := world.NewCombatParams()
			params.Type = enums.COMBAT_FIREDAMAGE
			// Fixed damage with no attacker, shield or physical armor.
			applied = g.CombatHealth(0, alice.V.Self, -baseHit, -baseHit, params)
		})
		if !applied {
			t.Fatal("Fight didn't find the target")
		}
		event, err := alice.Wait(func(e testclient.Event) bool {
			return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health != before
		}, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if got := int(before) - int(event.Stats.Health); got != int(want) {
			t.Fatalf("0xA0: fire damage=%d, expected=%d (HP %d→%d)", got, want, before, event.Stats.Health)
		}
	}
	setVoc := func(voc uint32) {
		w.onQueue(func(g *world.Game) { g.PlayerByID(alice.V.Self).SetVocation(voc) })
	}

	hit(t, baseHit)
	for _, boot := range boots {
		ok := t.Run(boot.name, func(t *testing.T) {
			sprite := w.s.Items.Get(int32(boot.id)).ClientID
			reg := regs[boot.id]
			equip := func() error {
				return alice.ThrowFromTile(boot.at, sprite, testclient.InventoryPos(feet), 1)
			}
			assertPlacement := func(equipped bool) {
				t.Helper()
				_, onTile := alice.V.FindItem(boot.at, sprite)
				item := alice.V.Inventory[feet]
				if equipped && (item == nil || item.ClientID != sprite || onTile) ||
					!equipped && (item != nil || !onTile) {
					t.Fatalf("boots %d: feet=%v, in the tile=%t, expected equipped=%t", boot.id, item, onTile, equipped)
				}
			}

			// queryAdd, queryMaxCount and postAdd choose the same node.
			move(t, equip, matchesInventorySlotItem(feet, sprite, -1), reg[script.MoveEventEquip], 3, true)
			assertPlacement(true)
			hit(t, boot.damage)

			drop := func() error { return alice.ThrowFromSlot(feet, boot.at, 1) }
			move(t, drop, matchesInventorySlotItem(feet, 0, 0), reg[script.MoveEventDeEquip], 1, true)
			assertPlacement(false)
			hit(t, baseHit)

			// Without clearing the slot ability, onEquipItem returns true before checking vocation.
			setVoc(4)
			move(t, equip, matchesGameText(enums.MSG_STATUS_SMALL, "You cannot dress this object there."),
				reg[script.MoveEventEquip], 1, false)
			assertPlacement(false)
			setVoc(1)

			t.Logf("Equip XML :%d [%d] / :%d [%d]: 0xA0 damage %d→%d→%d, vocation 4 rejected",
				reg[script.MoveEventEquip].XMLLine, reg[script.MoveEventEquip].XMLIndex,
				reg[script.MoveEventDeEquip].XMLLine, reg[script.MoveEventDeEquip].XMLIndex,
				baseHit, boot.damage, baseHit)
		})
		if !ok {
			return
		}
	}
}

func bootsMoveEventRegistrations(t *testing.T, ids ...uint16) map[uint16]map[script.MoveEventType]script.AuditRegistration {
	t.Helper()
	const file = "data/movements/movements.xml"
	doc, err := tools.ParseXMLFile(filepath.Join(refRoot(t), file))
	if err != nil {
		t.Fatal(err)
	}
	regs := make(map[uint16]map[script.MoveEventType]script.AuditRegistration, len(ids))
	for _, id := range ids {
		regs[id] = make(map[script.MoveEventType]script.AuditRegistration)
	}
	index := 0
	for _, node := range doc.Root.Children {
		if node.Type != tools.ElementNode {
			continue
		}
		index++
		n := datapackScriptEntry{xml: node}
		id := n.number("itemid")
		byEvent := regs[id]
		if byEvent == nil || n.attr("slot") != "feet" {
			continue
		}
		var event script.MoveEventType
		var callback string
		switch n.attr("type") {
		case "Equip":
			event, callback = script.MoveEventEquip, "onEquipItem"
		case "DeEquip":
			event, callback = script.MoveEventDeEquip, "onDeEquipItem"
		default:
			continue
		}
		if n.attr("event") != "function" || n.attr("value") != callback || byEvent[event].XMLIndex != 0 {
			t.Fatalf("%s:%d: native callback absent or duplicate to %d/%s", file, node.Line, id, n.attr("type"))
		}
		byEvent[event] = script.AuditRegistration{
			Mechanism: "movements", XMLFile: file, XMLLine: node.Line, XMLIndex: index,
			Selector: script.AuditSelector{Kind: "itemid", ID: int32(id), MoveType: event, SlotMask: uint32(items.SlotpFeet)},
			Callback: callback, Mode: script.AuditNative,
		}
	}
	for _, id := range ids {
		if len(regs[id]) != 2 {
			t.Fatalf("%s: expected pair Equip/DeEquip to %d, received %+v", file, id, regs[id])
		}
	}
	return regs
}

func TestXMLMovementsHandleItemMove860(t *testing.T) {
	const (
		xmlFile = "data/movements/movements.xml"
		dough   = 2693
		bread   = 2689
		oven    = 1786
		open    = 2579
		closed  = 2578
	)
	doc, err := tools.ParseXMLFile(filepath.Join(refRoot(t), xmlFile))
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(kind, file string, id int32, tileItem bool, moveType script.MoveEventType) script.AuditRegistration {
		t.Helper()
		var reg script.AuditRegistration
		index := 0
		for _, node := range doc.Root.Children {
			if node.Type != tools.ElementNode {
				continue
			}
			index++
			n := datapackScriptEntry{xml: node}
			if n.attr("type") != kind || n.attr("value") != file || int32(n.number("itemid")) != id ||
				tools.BooleanString(n.attr("tileitem")) != tileItem || n.attr("event") != "script" {
				continue
			}
			if reg.XMLIndex != 0 {
				t.Fatalf("%s %s (%d): duplicate record XML", kind, file, id)
			}
			reg = script.AuditRegistration{
				Mechanism: "movements", Selector: script.AuditSelector{Kind: "itemid", ID: id, MoveType: moveType},
				XMLFile: xmlFile, XMLLine: node.Line, XMLIndex: index, ScriptFile: "data/movements/scripts/" + file,
				Callback: "on" + kind, Mode: script.AuditScript,
			}
		}
		if reg.XMLIndex == 0 {
			t.Fatalf("%s %s (%d): register XML missing", kind, file, id)
		}
		return reg
	}
	add := lookup("AddItem", "dough.lua", oven, true, script.MoveEventAddTileItem)
	remove := lookup("RemoveItem", "trap.lua", open, false, script.MoveEventRemoveItem)

	at := position.New(20000, 20000, 7)
	west, east := position.New(at.X-1, at.Y, at.Z), position.New(at.X+1, at.Y, at.Z)
	north, south := position.New(at.X, at.Y-1, at.Z), position.New(at.X, at.Y+1, at.Z)
	nw, ne := position.New(at.X-1, at.Y-1, at.Z), position.New(at.X+1, at.Y-1, at.Z)
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			for pos, id := range map[position.Position]uint16{at: 0, west: dough, east: oven, north: dough, south: 0, nw: open, ne: 0} {
				if s.Game.Map.TileAt(pos) != nil {
					t.Errorf("fixedture tile already occupied: %v", pos)
					return nil
				}
				if err := loadScriptTestGround(s.Game, pos, id); err != nil {
					t.Error(err)
					return nil
				}
			}
			alice := levelEightKnight
			alice.pos = at
			return []gameTestCharacter{alice}
		},
	})
	c := w.clients["Alice"]
	for _, tc := range []struct {
		name          string
		from, to      position.Position
		callbackAt    position.Position
		before, after int32
		effect        enums.MagicEffect
		reg           script.AuditRegistration
	}{
		{"forno", west, east, east, dough, bread, enums.MAGIC_EFFECT_HITBY_FIRE, add},
		{"tile comum", north, south, position.Position{}, dough, dough, enums.MAGIC_EFFECT_NONE, script.AuditRegistration{}},
		{"retirada da armadilha", nw, ne, nw, open, closed, enums.MAGIC_EFFECT_POFF, remove},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := gameTestItemSprite(w.gameSessionFixture, tc.before), gameTestItemSprite(w.gameSessionFixture, tc.after)
			if before == 0 || after == 0 {
				t.Fatalf("absent sprites for %d → %d", tc.before, tc.after)
			}
			if _, found := c.V.FindItem(tc.to, after); found {
				t.Fatalf("item %d is already in destination", tc.after)
			}
			var calls []script.AuditCall
			w.onQueue(func(*world.Game) {
				w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
					if call.TimerID == 0 && call.Registration.Mechanism == "movements" {
						calls = append(calls, call)
					}
				})
			})
			t.Cleanup(func() { w.onQueue(func(*world.Game) { w.s.Scripts.SetAuditObserver(nil) }) })

			const timeout = 3 * time.Second
			mark := len(c.Hist)
			if err := c.ThrowFromTile(tc.from, before, tc.to, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Wait(func(e testclient.Event) bool {
				return e.Op == 0x6A && e.Pos == tc.to && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == before
			}, timeout); err != nil {
				t.Fatalf("0x78 did not publish the placement of %d: %v\n%s", tc.before, err, formatGameEventHistory(c.Hist[mark:]))
			}
			if err := c.RequestChannels(); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WaitOp(0xAB, timeout); err != nil {
				t.Fatal(err)
			}
			w.onQueue(func(*world.Game) { w.s.Scripts.SetAuditObserver(nil) })

			var transformed bool
			var effects []testclient.Event
			for _, e := range c.Hist[mark:] {
				if e.Op == 0xAB {
					break
				}
				if e.Pos == tc.to && e.Op == 0x6B && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == after {
					transformed = true
				}
				if e.Op == 0x83 && (e.Pos == tc.from || e.Pos == tc.to) {
					effects = append(effects, e)
				}
			}
			if _, found := c.V.FindItem(tc.from, before); found {
				t.Fatalf("item %d was at the origin", tc.before)
			}
			if _, found := c.V.FindItem(tc.to, after); !found {
				t.Fatalf("item %d absent at destination", tc.after)
			}
			if tc.reg.XMLIndex == 0 {
				if transformed || len(effects) != 0 || len(calls) != 0 {
					t.Fatalf("control: transformation=%t, %d effects, dispatches %+v", transformed, len(effects), calls)
				}
				return
			}
			// Transforming an item can notify the same tile before the outer movement callback returns.
			// The bread is already baked and the trap is at the destination, zero tiles away.
			if len(calls) != 4 || calls[0].ID == calls[1].ID {
				t.Fatalf("expected external dispatch and nested return of %s: %+v", tc.reg.Callback, calls)
			}
			checkScriptCallEnterExit(t, []script.AuditCall{calls[0], calls[3]}, tc.reg, true)
			checkScriptCallEnterExit(t, calls[1:3], tc.reg, true)
			if calls[0].Position != tc.callbackAt || calls[3].Position != tc.callbackAt ||
				calls[1].Position != tc.to || calls[2].Position != tc.to {
				t.Fatalf("position of the external dispatch %v and nested %v: %+v", tc.callbackAt, tc.to, calls)
			}
			if !transformed || len(effects) != 1 || effects[0].Pos != tc.to || effects[0].Value != uint32(tc.effect) {
				t.Fatalf("expected update %d → %d and an 0x83 %d in %v\n%s", tc.before, tc.after, tc.effect, tc.to, formatGameEventHistory(c.Hist[mark:]))
			}
			t.Logf("Movement effect %s:%d [%d %s], item %d → %d, effect 0x83=%d",
				tc.reg.XMLFile, tc.reg.XMLLine, tc.reg.XMLIndex, tc.reg.Callback, tc.before, tc.after, tc.effect)
		})
	}
}
