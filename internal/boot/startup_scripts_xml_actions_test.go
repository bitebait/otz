// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"maps"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

const (
	datapackActionsXMLPath = "data/actions/actions.xml"
	selfTargetPosition     = 0xFFFF
)

type datapackScriptCheck struct {
	enter, exit, lua, effect, pass bool
	cause                          string
}

func TestXMLActionsAndNPCsLoad(t *testing.T) {
	root := refRoot(t)
	doc, err := tools.ParseXMLFile(filepath.Join(root, datapackActionsXMLPath))
	if err != nil {
		t.Fatal(err)
	}
	npcs, err := filepath.Glob(filepath.Join(root, "data/npc/*.xml"))
	if err != nil || len(npcs) != 25 {
		t.Fatalf("NPCs stock: %d, error %v", len(npcs), err)
	}

	center := position.New(20000, 20000, 7)
	source := position.New(center.X+1, center.Y, center.Z)
	target := position.New(center.X, center.Y+1, center.Z)
	npcAt := position.New(center.X, center.Y-1, center.Z)
	w := startObservedGame(t, observedGameConfig{
		config:          "freePremium = true\n",
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			for z := center.Z - 1; z <= center.Z+1; z++ {
				for x := center.X - 3; x <= center.X+3; x++ {
					for y := center.Y - 3; y <= center.Y+3; y++ {
						at := position.New(x, y, z)
						if s.Game.Map.TileAt(at) != nil || loadScriptTestGround(s.Game, at, 0) != nil {
							return nil
						}
					}
				}
			}
			return []gameTestCharacter{{id: 11, name: "Alice", pos: center, level: 100, voc: 1, hp: 200, mana: 2000, maglevel: 50, items: [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}}}
		},
	})
	c := w.clients["Alice"]
	self := c.V.Self
	actions := map[datapackScriptEntryKey][]script.AuditRegistration{}
	var trace []script.AuditCall
	w.onQueue(func(*world.Game) {
		// Fix only the action VM's draws, so stock random branches are reproducible.
		rng := rand.New(rand.NewSource(110))
		L := w.s.Scripts.Actions.Interface().State()
		L.GetGlobal("math").(*lua.LTable).RawSetString("random", L.NewFunction(func(L *lua.LState) int {
			min, max := 1, L.OptInt(1, 0)
			switch L.GetTop() {
			case 0:
				L.Push(lua.LNumber(rng.Float64()))
				return 1
			case 2:
				min, max = max, L.CheckInt(2)
			}
			if max < min {
				L.ArgError(1, "interval is empty")
			}
			L.Push(lua.LNumber(min + rng.Intn(max-min+1)))
			return 1
		}))
		for _, reg := range w.s.Scripts.AuditRegistrations() {
			if reg.XMLFile == datapackActionsXMLPath {
				key := datapackScriptEntryKey{reg.XMLFile, reg.XMLIndex}
				actions[key] = append(actions[key], reg)
			}
		}
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.TimerID == 0 {
				trace = append(trace, call)
			}
		})
	})

	files := map[string]datapackScriptCheckCounts{}
	causes := map[string]datapackScriptFailureSummary{}
	record := func(file, row string, got datapackScriptCheck) {
		n := files[file]
		n.rows++
		for _, v := range []struct {
			ok    bool
			count *int
		}{
			{got.enter, &n.enter}, {got.exit, &n.exit}, {got.lua, &n.lua}, {got.effect, &n.effect}, {got.pass, &n.pass},
		} {
			if v.ok {
				(*v.count)++
			}
		}
		files[file] = n
		if got.cause != "" {
			cause := causes[got.cause]
			if cause.count == 0 {
				cause.first = row
			}
			cause.count++
			causes[got.cause] = cause
		}
	}

	actionCount := 0
	for _, node := range doc.Root.Children {
		if node.Type != tools.ElementNode {
			continue
		}
		actionCount++
		regs := actions[datapackScriptEntryKey{datapackActionsXMLPath, actionCount}]
		slices.SortFunc(regs, func(a, b script.AuditRegistration) int { return int(a.Selector.ID - b.Selector.ID) })
		got := datapackScriptCheck{cause: "action has no active registration"}
		if len(regs) != 0 {
			got = exerciseDatapackItemAction(t, w, c, regs[0], source, target, &trace)
		}
		record(datapackActionsXMLPath, fmt.Sprintf("%s:%d node %d", datapackActionsXMLPath, node.Line, actionCount), got)
		if scriptFile, _ := node.ReadString("value"); actionCount == 54 && (scriptFile != "liquids/antidote_potion.lua" ||
			!got.enter || !got.exit || !got.lua || !got.effect || got.pass ||
			got.cause != "Lua stock: antidote_potion.lua:30 attempt to index global 'potion' (a nil value)") {
			t.Errorf("node 54: expected consumption/dispell before stock error: %+v", got)
		}
	}
	if actionCount != 330 || files[datapackActionsXMLPath].pass == 0 {
		t.Errorf("stock actions: records=%d, PASS=%d", actionCount, files[datapackActionsXMLPath].pass)
	}

	// XML processed on the next onThink has the longest delay (500 ms on the World clock).
	for _, path := range npcs {
		file := "data/npc/" + filepath.Base(path)
		got, keyword := exerciseDatapackNPCDialogue(t, w, c, path, npcAt, self, &trace)
		record(file, file+" ("+keyword+")", got)
		t.Logf("NPC dialogue %s hi + %q: %s", file, keyword, got.cause)
	}

	var total datapackScriptCheckCounts
	for _, file := range slices.Sorted(maps.Keys(files)) {
		n := files[file]
		t.Logf("XML dialogue %s total=%d Enter=%d Exit=%d Lua=%d effect=%d PASS=%d", file, n.rows, n.enter, n.exit, n.lua, n.effect, n.pass)
		total.rows += n.rows
		total.enter += n.enter
		total.exit += n.exit
		total.lua += n.lua
		total.effect += n.effect
		total.pass += n.pass
	}
	t.Logf("XML dialogue totals total=%d Enter=%d Exit=%d Lua=%d effect=%d PASS=%d", total.rows, total.enter, total.exit, total.lua, total.effect, total.pass)
	for _, label := range slices.Sorted(maps.Keys(causes)) {
		cause := causes[label]
		t.Logf("dialogue failure %d %s (%s)", cause.count, label, cause.first)
	}
	if total.rows != 355 || total.pass == files[datapackActionsXMLPath].pass {
		t.Errorf("incomplete sneep: records=%d, PASS of NPC=%d", total.rows, total.pass-files[datapackActionsXMLPath].pass)
	}
}

func recordScriptDispatchResult(row *datapackScriptCheck, calls []script.AuditCall) bool {
	begun := map[uint64]bool{}
	accepted := false
	for _, call := range calls {
		switch call.Phase {
		case script.AuditEnter:
			begun[call.ID] = true
			row.enter = true
		case script.AuditExit:
			row.exit = true
			if call.Error != "" {
				if !row.lua {
					row.cause = summarizeLuaDiagnostic(call.Error)
				}
				row.lua = true
			}
			if begun[call.ID] {
				delete(begun, call.ID)
				accepted = accepted || call.Result == true
			} else if !row.lua {
				row.cause = "Exit without Enter in the same dispatch"
			}
		}
	}
	if len(begun) != 0 && !row.lua {
		row.cause = "Enter without Exit in the same dispatch"
	}
	return accepted
}

func exerciseDatapackItemAction(t *testing.T, w *observedGameFixture, c *testclient.Game, reg script.AuditRegistration, from, to position.Position, trace *[]script.AuditCall) datapackScriptCheck {
	t.Helper()
	self, previous := c.V.Self, len(c.Hist)
	var calls []script.AuditCall
	var got datapackScriptCheck
	family := strings.TrimPrefix(reg.ScriptFile, "data/actions/scripts/")
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(self)
		p.SetVocation(1)
		if family == "liquids/potions.lua" && reg.Selector.ID == 7588 {
			p.SetVocation(4) // strong health potion: knight or paladin
		}
		if backpack := p.InventoryItem(world.SLOT_BACKPACK); backpack != nil {
			for _, item := range slices.Clone(backpack.Contents()) {
				g.RemoveItem(item, -1)
			}
		}
		home := position.New(from.X-1, from.Y, from.Z)
		if p.Position() != home && g.TeleportThing(&p.Creature, nil, home, false, false) != enums.RET_NOERROR {
			got.cause = "fixture: could not return the actor to the starting position"
			return
		}
		// Set up before sampling; each round starts without food or potion cooldown.
		for _, typ := range []int32{enums.ConditionRegeneration, enums.ConditionExhaust} {
			g.RemoveCondition(self, uint32(typ), 0)
		}
		wipe := func(at position.Position) {
			tile := g.Map.TileAt(at)
			for _, item := range slices.Clone(tile.Items()) {
				g.RemoveItem(item, -1)
			}
			if ground := tile.Ground(); ground == nil {
				tile.InternalAddItem(g.CreateItem(4526, 1))
			} else if ground.ID != 4526 {
				g.TransformItem(ground, 4526, -1)
			}
		}
		wipe(from)
		wipe(to)

		src, dst, count := actionFixtureItems(family, uint16(reg.Selector.ID))
		put := func(at position.Position, id, count uint16) (*world.Item, position.PositionEx) {
			tile := g.Map.TileAt(at)
			it := g.CreateItem(id, count)
			if it == nil {
				return nil, position.PositionEx{}
			}
			if it.IsGroundTile() {
				// Use the ground itself as the script's target/source.
				it = g.TransformItem(tile.Ground(), id, int32(count))
			} else {
				tile.InternalAddItem(it)
			}
			for i := uint32(0); i < tile.ThingCount(); i++ {
				if item, _ := tile.GetThing(i); item == it && it != nil && it.ID == id {
					return it, position.PositionEx{Position: at, StackPos: int16(i)}
				}
			}
			return nil, position.PositionEx{}
		}
		it, fromEx := put(from, src, count)
		if it == nil {
			got.cause = "fixture: source item unavailable"
			return
		}
		switch reg.Selector.Kind {
		case "actionid":
			it.SetActionID(reg.Selector.ID)
		case "uniqueid":
			it.SetUniqueID(reg.Selector.ID)
		}
		if family == "other/teleport.lua" && src == 1369 {
			it.SetActionID(100) // Well enabled in teleport.lua.
		}
		var toEx position.PositionEx
		switch dst {
		case 0:
			// With no XML target, 0x82 supplies the item itself as itemEx.
		case selfTargetPosition:
			toEx = position.PositionEx{Position: p.Position(), StackPos: int16(p.StackPos())}
		default:
			if target, ex := put(to, dst, 1); target != nil {
				if family == "other/createbread.lua" && src == 2692 {
					target.SetSubType(1) // water
				}
				toEx = ex
			} else {
				got.cause = "fixture: target item unavailable (" + family + ")"
				return
			}
		}
		if reg.XMLIndex == 54 {
			g.ApplyCondition(self, world.ConditionSpec{
				Type: uint32(enums.ConditionPoison), ID: enums.CONDITIONID_COMBAT, Ticks: 60000, Delayed: true,
				Damage: &world.DamageSpec{Period: -1, TickInterval: 60000},
			})
		}
		snapshot := func() string {
			var out strings.Builder
			fmt.Fprintf(&out, "%+v:%v:%d:%d:%d:", snapshotScriptTestPlayer(p), p.Position(), p.Mana(), p.Soul(), p.Food())
			for s := world.SLOT_FIRST; s < world.SLOT_LAST; s++ {
				if obj := p.InventoryItem(s); obj != nil {
					fmt.Fprintf(&out, "%d:%d:%d,", s, obj.ID, obj.SubType())
					for _, child := range obj.Contents() {
						fmt.Fprintf(&out, "%d:%d,", child.ID, child.SubType())
					}
				}
			}
			for _, at := range []position.Position{from, to} {
				tile := g.Map.TileAt(at)
				out.WriteString(snapshotScriptTestTile(tile))
				for _, obj := range tile.Items() {
					fmt.Fprintf(&out, "%d:%d,", obj.ID, obj.SubType())
				}
			}
			return out.String()
		}
		before := snapshot()
		*trace = (*trace)[:0]
		p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckBeginMarker)
		if dst == 0 {
			w.s.Game.Scripts.UseItem(p, it, fromEx, 0)
		} else {
			w.s.Game.Scripts.UseItemEx(p, it, fromEx, toEx, false, 0)
		}
		got.effect = before != snapshot()
		if reg.XMLIndex == 54 {
			got.effect = it.Tile() == nil && !p.HasCondition(uint32(enums.ConditionPoison), 0)
		}
		calls = append(calls, (*trace)...)
		p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckEndMarker)
	})
	if got.cause != "" {
		return got
	}
	if _, err := c.Wait(matchesGameText(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckEndMarker), 2*time.Second); err != nil {
		t.Fatalf("Action XML knot %d, barrier 8.60: %v", reg.XMLIndex, err)
	}
	var own []script.AuditCall
	for _, call := range calls {
		if call.Registration == reg {
			own = append(own, call)
		}
	}
	accepted := recordScriptDispatchResult(&got, own)
	// A visible specialized effect may leave inventory and tile unchanged.
	started := false
	for _, e := range c.Hist[previous:] {
		if matchesGameText(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckBeginMarker)(e) {
			started = true
			continue
		}
		if !started {
			continue
		}
		if matchesGameText(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckEndMarker)(e) {
			// Hist also includes events after the marker in the same packet.
			break
		}
		switch family {
		case "other/music.lua", "other/fireworksrocket.lua", "tools/fishing.lua":
			got.effect = got.effect || e.Op == 0x83 && e.Value != uint32(enums.MAGIC_EFFECT_POFF)
		case "other/spellbook.lua":
			got.effect = got.effect || e.Op == 0x96
		case "other/watch.lua":
			got.effect = got.effect || e.Op == 0xB4 && strings.HasPrefix(e.Text, "The time is ")
		case "other/dolls.lua":
			got.effect = got.effect || e.Op == 0xAA && e.Pos == from && e.Class == byte(enums.SPEAK_MONSTER_SAY)
		}
	}
	if len(own) != len(calls) && reg.XMLIndex != 54 {
		got.effect = false // Do not credit the fallback effect to this registration.
	}
	switch {
	case got.lua && reg.XMLIndex == 54:
		for _, call := range own {
			if strings.Contains(call.Error, "antidote_potion.lua:30") {
				got.cause = "Lua stock: antidote_potion.lua:30 " + strings.TrimPrefix(summarizeLuaDiagnostic(call.Error), "Lua: ")
			}
		}
	case got.cause != "":
	case len(own) == 0:
		got.cause = "active action was not dispatched"
	case !accepted:
		got.cause = "action rejected the request: " + family
	case !got.effect:
		got.cause = "no change attributable to the action: " + family
	default:
		got.pass = true
	}
	return got
}

func actionFixtureItems(family string, id uint16) (src, dst, count uint16) {
	src, count = id, 1
	switch family {
	case "default.lua":
		src, dst = 2376, 2098
	case "quests/system.lua":
		src = 1740
	case "quests/annihilator.lua":
		src = 1945
	case "tools/machete.lua":
		dst = 2782
	case "tools/scythe.lua":
		dst = 2739
	case "tools/fishing.lua":
		dst = 4620
	case "tools/shovel.lua":
		dst = 468
	case "tools/rope.lua":
		dst = 384
	case "tools/pick.lua":
		dst = 7200
	case "tools/skinning.lua":
		dst = 2830
		if id == 5942 {
			dst = 2956
		}
	case "liquids/containers.lua":
		dst, count = selfTargetPosition, 1 // Subtype 1 is water in Lua.
	case "liquids/potions.lua", "liquids/antidote_potion.lua", "other/spellwand.lua":
		dst = selfTargetPosition
	case "other/enchanting.lua":
		dst = map[uint16]uint16{2147: 2342, 2146: 7508, 2149: 7516, 2150: 7512, 7760: 9934}[id]
		if dst == 0 {
			dst = 2383
		}
	case "other/createbread.lua":
		dst = 1381
		if id == 2692 {
			dst = 2006
		}
	case "other/pumpkinhead.lua":
		dst = 2048
		if id == 2566 {
			dst = 2683
		}
	case "other/changegold.lua":
		count = 100
	}
	return
}
