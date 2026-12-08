// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type datapackScriptEntryKey struct {
	file  string
	index int
}

type datapackScriptEntry struct {
	datapackScriptEntryKey
	kind string
	xml  *tools.XMLNode
}

func (n datapackScriptEntry) attr(name string) string {
	value, _ := n.xml.ReadString(name)
	return value
}

func (n datapackScriptEntry) number(name string) uint16 {
	value, _ := n.xml.ReadInteger(name)
	return uint16(value)
}

type datapackScriptCheckCounts struct {
	rows, enter, exit, lua, effect, pass int
}

type datapackScriptFailureSummary struct {
	count int
	first string
}

const (
	scriptCheckBeginMarker = "[script check begin]"
	scriptCheckEndMarker   = "[script check end]"
)

// This is a coverage sweep. An unresolved datapack entry is reported and remains unresolved.
func TestDatapackXMLScriptCoverage(t *testing.T) {
	root := refRoot(t)
	var nodes []datapackScriptEntry
	for _, category := range []string{"spells", "movements", "talkactions"} {
		file := "data/" + category + "/" + category + ".xml"
		doc, err := tools.ParseXMLFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		index := 0
		for _, node := range doc.Root.Children {
			if node.Type != tools.ElementNode {
				continue
			}
			index++
			kind := node.Name
			if category == "movements" {
				kind, _ = node.ReadString("type")
			}
			nodes = append(nodes, datapackScriptEntry{datapackScriptEntryKey{file, index}, kind, node})
		}
		if index == 0 {
			t.Fatalf("XML empty: %s", file)
		}
	}

	center := position.New(20000, 20000, 7)
	east := position.New(center.X+1, center.Y, center.Z)
	bobPos := position.New(center.X, center.Y-1, center.Z)
	alice := gameTestCharacter{pos: center, level: 200, maglevel: 20, mana: 10000,
		items: [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}}
	bob := gameTestCharacter{id: 21, name: "Bob", pos: bobPos, level: 100, voc: 4}
	w := startObservedGame(t, observedGameConfig{
		// RuneSpell::executeUse consumes the rune outside the callback.
		config:          "freePremium = true\nremoveRuneCharges = false\n",
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			for x := center.X - 6; x <= center.X+6; x++ {
				for y := center.Y - 6; y <= center.Y+6; y++ {
					at := position.New(x, y, center.Z)
					if s.Game.Map.TileAt(at) != nil || loadScriptTestGround(s.Game, at, 0) != nil {
						return nil
					}
				}
			}
			return []gameTestCharacter{alice, bob}
		},
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, "UPDATE players SET health=5000,healthmax=10000 WHERE id IN (11,21)")
			for _, node := range nodes {
				if node.kind == "instant" && tools.BooleanString(node.attr("needlearn")) {
					if _, err := db.Exec("INSERT INTO player_spells(player_id,name) VALUES(11,?)", node.attr("name")); err != nil {
						t.Fatal(err)
					}
				}
			}
		},
	})
	if w.s.ConfigHolder.Load().Bool(config.RemoveRuneCharges) {
		t.Fatal("fixture of runes with automatic load consumption")
	}
	c := w.clients["Alice"]
	ids := map[datapackScriptEntryKey][]script.AuditRegistration{}
	var capture bool
	var trace []script.AuditCall
	w.onQueue(func(_ *world.Game) {
		for _, r := range w.s.Scripts.AuditRegistrations() {
			key := datapackScriptEntryKey{r.XMLFile, r.XMLIndex}
			ids[key] = append(ids[key], r)
		}
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if capture && call.TimerID == 0 {
				trace = append(trace, call)
			}
		})
	})

	files := map[string]datapackScriptCheckCounts{}
	kinds := map[string]datapackScriptCheckCounts{}
	causes := map[string]datapackScriptFailureSummary{}
	counts := func(c datapackScriptCheckCounts, enter, exit, lua, effect, pass bool) datapackScriptCheckCounts {
		c.rows++
		for _, v := range []struct {
			ok bool
			n  *int
		}{{enter, &c.enter}, {exit, &c.exit}, {lua, &c.lua}, {effect, &c.effect}, {pass, &c.pass}} {
			if v.ok {
				(*v.n)++
			}
		}
		return c
	}
	for _, node := range nodes {
		regs := ids[node.datapackScriptEntryKey]
		reason := "inactive or overridden registration"
		var enter, exit, lua, effect bool
		switch {
		case node.kind == "AddItem" || node.kind == "RemoveItem":
			reason = "AddItem/RemoveItem outside this sample"
		case len(regs) != 0:
			slices.SortStableFunc(regs, func(a, b script.AuditRegistration) int {
				if node.attr("filter") == "word-spaced" {
					aSpaced := strings.Contains(a.Selector.Name, " ")
					bSpaced := strings.Contains(b.Selector.Name, " ")
					if aSpaced != bSpaced {
						if aSpaced {
							return -1
						}
						return 1
					}
				}
				if a.Selector.ID != b.Selector.ID {
					return int(a.Selector.ID - b.Selector.ID)
				}
				return strings.Compare(a.Selector.Name, b.Selector.Name)
			})
			reg := regs[0]
			trace = trace[:0]
			beginHist, icons := len(c.Hist), c.V.Icons
			var invoked, changed bool
			w.onQueue(func(g *world.Game) {
				p := g.PlayerByID(c.V.Self)
				if p == nil {
					reason = "actor disconnected"
					return
				}
				run := func(act func()) {
					before := snapshotScriptTestPlayer(p)
					invoked = true
					p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckBeginMarker)
					capture = true
					act()
					capture = false
					changed = before != snapshotScriptTestPlayer(p)
					p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckEndMarker)
				}
				reason = ""
				switch node.kind {
				case "instant", "conjure", "rune":
					reason = exerciseDatapackSpell(g, w, p, node, reg, center, east, bobPos, run)
				case "talkaction":
					reason = exerciseDatapackTalkAction(g, w, p, reg, center, run)
				default:
					var moveEffect bool
					moveEffect, reason = exerciseDatapackMoveEvent(g, w, p, node, reg, center, run)
					changed = changed || moveEffect
				}
			})
			if invoked {
				_, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == scriptCheckEndMarker }, 2*time.Second)
				if err != nil {
					t.Fatalf("%s:%d %s: end of sample 8.60: %v", node.file, node.xml.Line, reg.Callback, err)
				}
				var feedback string
				movement := reg.Mechanism == "movements"
				effect, feedback = classifyScriptClientFeedback(c.Hist[beginHist:], reg.Selector.Name, icons, movement)
				switch reg.Selector.Name {
				case "/closeserver", "/openserver":
					want := world.GAMESTATE_NORMAL
					if reg.Selector.Name == "/closeserver" {
						want = world.GAMESTATE_CLOSED
					}
					w.onQueue(func(g *world.Game) {
						if g.GameState() != want {
							reason = "state transition was not observed"
						} else {
							changed = true
						}
					})
				}
				effect = effect || changed
				beginIDs := map[uint64]bool{}
				var diagnostic string
				var accepted, competingCallback bool
				for _, call := range trace {
					if call.Registration != reg {
						competingCallback = competingCallback || call.Phase == script.AuditEnter
						continue
					}
					if call.Phase == script.AuditEnter {
						enter = true
						beginIDs[call.ID] = true
						continue
					}
					exit = true
					if call.Error != "" {
						lua = true
						diagnostic = summarizeLuaDiagnostic(call.Error)
					}
					if beginIDs[call.ID] {
						delete(beginIDs, call.ID)
						accepted = accepted || call.Result == true || call.Result == uint32(1)
					}
				}
				unattributed := movement && competingCallback && effect
				if unattributed {
					effect = false
				}
				if want := expectedMissingCommandParam(reg.Selector.Name); want != "" &&
					(!enter || !exit || len(beginIDs) != 0 || lua || effect || feedback != want) {
					t.Errorf("%s: expected Enter/Exit and refusal by parameter %q, effect=%t message=%q", reg.Selector.Name, want, effect, feedback)
				}
				switch {
				case lua:
					reason = diagnostic
				case !enter && exit:
					reason = "callback setup incomplete"
				case !enter && reason == "" && feedback != "":
					reason = "precondition: " + feedback
				case !enter && reason == "":
					reason = "selector did not dispatch the registration"
				case reason != "":
				case !exit || len(beginIDs) != 0:
					reason = "callback did not emit Exit in the same dispatch"
				case !accepted && node.kind != "talkaction" && feedback != "":
					reason = "callback rejected the request: " + feedback
				case !accepted && node.kind != "talkaction":
					reason = "callback rejected the request without a message"
				case unattributed:
					reason = "unattributed effect: movement ran another callback"
				case !effect && feedback != "":
					reason = "rejection response without an effect: " + feedback
				case !effect:
					reason = "no effect observed: " + node.attr("value")
				}
			}
		}
		pass := reason == ""
		files[node.file] = counts(files[node.file], enter, exit, lua, effect, pass)
		kinds[node.kind] = counts(kinds[node.kind], enter, exit, lua, effect, pass)
		if !pass {
			cause := causes[reason]
			if cause.count == 0 {
				cause.first = fmt.Sprintf("%s:%d [%d %s %s]", node.file, node.xml.Line, node.index, node.kind, node.attr("value"))
			}
			cause.count++
			causes[reason] = cause
		}
	}
	for _, key := range []string{"spells", "movements", "talkactions"} {
		file := "data/" + key + "/" + key + ".xml"
		t.Logf("script coverage %s %+v", file, files[file])
	}
	for _, key := range []string{"instant", "conjure", "rune", "talkaction", "StepIn", "StepOut", "Equip", "DeEquip", "AddItem", "RemoveItem"} {
		c := kinds[key]
		t.Logf("script coverage %s %+v", key, c)
		switch key {
		case "AddItem", "RemoveItem":
		default:
			if c.enter == 0 || c.exit == 0 || c.pass == 0 {
				t.Errorf("%s has no complete script sample with an effect", key)
			}
		}
	}
	order := make([]string, 0, len(causes))
	for cause := range causes {
		order = append(order, cause)
	}
	slices.SortFunc(order, func(a, b string) int {
		if delta := causes[b].count - causes[a].count; delta != 0 {
			return delta
		}
		return strings.Compare(a, b)
	})
	for _, cause := range order {
		t.Logf("script failure %d × %s (%s)", causes[cause].count, cause, causes[cause].first)
	}
}

// 4526 is neutral ground; a ground candidate replaces it.
func loadScriptTestGround(g *world.Game, at position.Position, id uint16) error {
	spec := []otbm.ItemData{{ID: 4526}}
	if id != 0 {
		if g.Items.Get(int32(id)).IsGroundTile() {
			spec[0].ID = id
		} else {
			spec = append(spec, otbm.ItemData{ID: id})
		}
	}
	return g.LoadTile(at, 0, 0, spec)
}

func equipScriptTestItem(g *world.Game, p *world.Player, slot world.Slot, id, count uint16) bool {
	if old := p.InventoryItem(slot); old != nil {
		g.RemoveItem(old, -1)
	}
	it := g.CreateItem(id, count)
	if it == nil {
		return false
	}
	rv, _ := g.AddPlayerItem(p, it, false, slot)
	return rv == enums.RET_NOERROR && p.InventoryItem(slot) != nil && p.InventoryItem(slot).ID == id
}

func assignAllowedTestVocation(p *world.Player, vocations map[int32]bool) {
	voc := int32(1)
	for id := range vocations {
		if id < voc || !vocations[voc] {
			voc = id
		}
	}
	p.SetVocation(uint32(voc))
}

func exerciseDatapackSpell(g *world.Game, w *observedGameFixture, p *world.Player, n datapackScriptEntry, reg script.AuditRegistration, center, east, bobPos position.Position, run func(func())) string {
	bob := g.PlayerByName("Bob")
	if bob == nil {
		return "falta alvo da fixture"
	}
	g.TeleportThing(&p.Creature, nil, center, false, false)
	g.TeleportThing(&bob.Creature, nil, bobPos, false, false)
	for x := center.X - 6; x <= center.X+6; x++ {
		for y := center.Y - 6; y <= center.Y+6; y++ {
			g.CleanTile(position.New(x, y, center.Z), false)
		}
	}
	for _, actor := range []*world.Player{p, bob} {
		g.RemoveConditions(&actor.Creature, false)
		g.CreatureAddHealth(&actor.Creature, 5000-actor.Health(), enums.MAGIC_EFFECT_NONE, enums.COLOR_NONE, true)
	}
	if strings.HasPrefix(n.attr("value"), "party/") {
		if p.PartyLeader() == nil {
			g.PlayerInviteToParty(p.ID(), bob.ID())
			g.PlayerJoinParty(bob.ID(), p.ID())
		}
	} else {
		if bob.PartyLeader() != nil {
			g.PlayerLeaveParty(bob.ID())
		}
		g.PlayerSetFightModes(p.ID(), world.FIGHTMODE_BALANCED, world.CHASEMODE_STANDSTILL, world.SECUREMODE_OFF)
		g.PlayerSetAttackedCreature(p.ID(), bob.ID())
	}
	p.SetDirection(position.EAST)
	const hand = world.SLOT_LEFT
	if n.kind == "rune" {
		id := uint16(reg.Selector.ID)
		spell := w.s.Scripts.Spells.GetRuneSpell(uint32(id))
		assignAllowedTestVocation(p, spell.VocationMap())
		g.CreatureAddMana(&p.Creature, p.MaxMana()-p.Mana(), false)
		if !equipScriptTestItem(g, p, hand, id, n.number("charges")) {
			return "rune could not be equipped in hand"
		}
		at, target, stack := east, uint32(0), int16(0)
		if tools.BooleanString(n.attr("needtarget")) {
			at, target, stack = bobPos, bob.ID(), int16(bob.StackPos())
		} else if strings.EqualFold(n.attr("value"), "chameleon") {
			at = center
		} else if n.attr("value") == "support/destroy field rune.lua" {
			g.CreateItemAt(1492, 1, at) // removable fire field
		}
		rv := enums.RET_NOERROR
		run(func() {
			rv = g.Scripts.UseItemEx(p, p.InventoryItem(hand), position.NewEx(0xffff, uint16(hand), 0, 0),
				position.PositionEx{Position: at, StackPos: stack}, false, target)
		})
		if rv != enums.RET_NOERROR {
			return fmt.Sprintf("Rune precondition: ReturnValue %d", rv)
		}
		return ""
	}

	words := reg.Selector.Name
	spell := w.s.Scripts.Spells.GetInstantSpellByWords(words)
	assignAllowedTestVocation(p, spell.VocationMap())
	g.CreatureAddMana(&p.Creature, p.MaxMana()-p.Mana(), false)
	p.ChangeSoul(100)
	reagent := n.number("reagentId")
	if tools.BooleanString(n.attr("needweapon")) {
		reagent = 2376
	}
	if reagent != 0 && !equipScriptTestItem(g, p, hand, reagent, 1) {
		return "reagent or weapon could not be equipped in hand"
	}
	if spell.HasParam() {
		param := "Bob"
		switch strings.ToLower(spell.Function()) {
		case "illusion", "summonmonster":
			param = "Rat"
		case "levitate":
			param = "up"
		}
		words += " " + param
	}
	run(func() { g.Scripts.OnSpellSay(p, words) })
	return ""
}

func exerciseDatapackTalkAction(g *world.Game, w *observedGameFixture, p *world.Player, reg script.AuditRegistration, center position.Position, run func(func())) string {
	p.SetGroup(6) // Original groups.xml God for commands with access=5.
	g.TeleportThing(&p.Creature, nil, center, false, false)
	p.SetDirection(position.EAST)
	words := reg.Selector.Name
	ta := w.s.Scripts.TalkActions.ByWords(words)
	param := ""
	switch words {
	case "/closeserver":
		if bob := g.PlayerByName("Bob"); bob != nil {
			bob.SetGroup(6) // CanAlwaysLogin keeps the helper present during test shutdown.
		}
	case "/shutdown":
		param = "invalido" // Enters the callback without closing the server or scheduling shutdown.
	case "/save":
		param = "Inexistente" // Exercises lookup with persistence outside this sweep.
	case "/clean":
		param = "tile" // Confines cleanup to the fixture tile.
	case "/a":
		param = "1"
	case "/m":
		param = "Rat"
	case "/n":
		param = "Aldo"
	}
	if param == "" && ta.Filter() == script.TalkFilterWordSpaced && !strings.Contains(words, " ") {
		param = " "
	}
	if param != "" {
		separator := " "
		if ta.Filter() == script.TalkFilterQuotation {
			separator = " \""
		}
		words += separator + param
	}
	channel := uint16(max(0, ta.Channel()))
	before := p.Position()
	run(func() { g.Scripts.OnTalkAction(p, channel, words, false) })
	// Record validation text separately from the admin command's effect.
	if reg.Selector.Name == "/shutdown" || reg.Selector.Name == "/save" {
		return "command validation probe"
	}
	if reg.Selector.Name == "/a" && p.Position() == before {
		return "tile prevents movement"
	}
	return ""
}

func exerciseDatapackMoveEvent(g *world.Game, w *observedGameFixture, p *world.Player, n datapackScriptEntry, reg script.AuditRegistration, center position.Position, run func(func())) (bool, string) {
	key := reg.Selector
	id := uint16(key.ID)
	if key.Kind != "itemid" {
		return false, "fixture has no position/UID/AID selector"
	}
	g.RemoveConditions(&p.Creature, false)
	g.CreatureAddHealth(&p.Creature, 5000-p.Health(), enums.MAGIC_EFFECT_NONE, enums.COLOR_NONE, true)
	g.TeleportThing(&p.Creature, nil, center, false, false)
	scripts := g.Scripts
	if key.MoveType == script.MoveEventStepIn || key.MoveType == script.MoveEventStepOut {
		// Give each case its own tile and neighbors because scripts can move items and creatures.
		at := position.New(21000+uint16(n.index%24)*5, 21000+uint16(n.index/24)*5, center.Z)
		for x := at.X - 2; x <= at.X+2; x++ {
			for y := at.Y - 2; y <= at.Y+2; y++ {
				pos := position.New(x, y, at.Z)
				itemID := uint16(0)
				if pos == at {
					itemID = id
				}
				if err := loadScriptTestGround(g, pos, itemID); err != nil {
					return false, "item type unavailable for the tile"
				}
			}
		}
		safe := position.New(at.X-1, at.Y, at.Z)
		from, to := safe, at
		if key.MoveType == script.MoveEventStepOut {
			from, to = at, safe
		}
		g.Scripts = nil
		g.TeleportThing(&p.Creature, nil, from, false, false)
		g.Scripts = scripts
		tile := g.Map.TileAt(at)
		if key.MoveType == script.MoveEventStepOut && n.attr("value") == "drown.lua" {
			scripts.OnCreatureMove(&p.Creature, &p.Creature, g.Map.TileAt(safe), tile, true)
		}
		// World publishes the new position before StepOut and StepIn.
		// Set up that position and dispatch only the direction selected by XML.
		g.Scripts = nil
		rv := g.TeleportThing(&p.Creature, nil, to, false, false)
		g.Scripts = scripts
		if rv != enums.RET_NOERROR || p.Position() != to {
			return false, "fixture did not reach the destination tile"
		}
		before := snapshotScriptTestTile(tile)
		run(func() {
			scripts.OnCreatureMove(&p.Creature, &p.Creature, g.Map.TileAt(from), g.Map.TileAt(to), key.MoveType == script.MoveEventStepIn)
		})
		return snapshotScriptTestTile(tile) != before || p.Position() != to, ""
	}

	slot := pickScriptTestSlot(uint16(key.SlotMask), n.attr("slot"))
	if slot == world.SLOT_WHEREEVER {
		return false, "slot is unavailable in the fixture"
	}
	for _, event := range w.s.Scripts.MoveEvents.ByItemID(key.ID, key.MoveType) {
		if event.Slot() == key.SlotMask {
			assignAllowedTestVocation(p, event.VocEquipMap())
			break
		}
	}
	g.Scripts = nil
	ok := equipScriptTestItem(g, p, slot, id, 1)
	g.Scripts = scripts
	if !ok {
		return false, "item could not be equipped in the slot"
	}
	it := p.InventoryItem(slot)
	if key.MoveType == script.MoveEventDeEquip {
		// The exit callback needs an active ability and the post-equip ID.
		if it.Type().TransformEquipTo != 0 && it.Type().TransformEquipTo != id {
			return false, "unequipping uses a different ID after transformation"
		}
		g.EquipItem(p.ID(), it, slot, false, world.WieldReq{})
	}
	run(func() {
		if key.MoveType == script.MoveEventEquip {
			scripts.OnPlayerEquip(p, it, slot, false)
		} else {
			scripts.OnPlayerDeEquip(p, it, slot, true)
		}
	})
	after := p.InventoryItem(slot)
	changed := after == nil || after.ID != id
	g.Scripts = nil
	if after != nil {
		if key.MoveType == script.MoveEventEquip {
			g.DeEquipItem(p.ID(), after, slot, false)
		}
		g.RemoveItem(after, -1)
	}
	g.Scripts = scripts
	return changed, ""
}

func snapshotScriptTestTile(tile *world.Tile) string {
	var state strings.Builder
	if ground := tile.Ground(); ground != nil {
		fmt.Fprintf(&state, "%d:%d:%d,", ground.ID, ground.ItemCount(), ground.Decaying())
	}
	for _, item := range tile.Items() {
		fmt.Fprintf(&state, "%d:%d:%d,", item.ID, item.ItemCount(), item.Decaying())
	}
	return state.String()
}

type scriptTestPlayerSnapshot struct {
	health, maxHealth, maxMana, speed int32
	level, magic, guild, group        uint32
	light                             enums.LightInfo
	outfit                            enums.Outfit
	skills                            [7]int32
	conditions                        [4]bool
}

func snapshotScriptTestPlayer(p *world.Player) scriptTestPlayerSnapshot {
	state := scriptTestPlayerSnapshot{
		health: p.Health(), maxHealth: p.MaxHealth(), maxMana: p.MaxMana(), speed: p.Speed(),
		level: p.Level(), magic: p.MagicLevel(), guild: p.GuildID(), group: p.GroupID(),
		light: p.CreatureLight(), outfit: p.Outfit(),
	}
	for skill := enums.SKILL_FIRST; skill <= enums.SKILL_LAST; skill++ {
		state.skills[skill] = p.Skill(skill, world.SKILL_LEVEL)
	}
	for i, kind := range []int32{enums.ConditionRegeneration, enums.ConditionDrown, enums.ConditionPoison, enums.ConditionInvisible} {
		state.conditions[i] = p.HasCondition(uint32(kind), 0)
	}
	return state
}

func pickScriptTestSlot(mask uint16, name string) world.Slot {
	for _, candidate := range []struct {
		mask uint16
		slot world.Slot
	}{
		{items.SlotpHead, world.SLOT_HEAD}, {items.SlotpNecklace, world.SLOT_NECKLACE},
		{items.SlotpBackpack, world.SLOT_BACKPACK}, {items.SlotpArmor, world.SLOT_ARMOR},
		{items.SlotpRight | items.SlotpTwoHand, world.SLOT_RIGHT}, {items.SlotpLeft, world.SLOT_LEFT},
		{items.SlotpLegs, world.SLOT_LEGS}, {items.SlotpFeet, world.SLOT_FEET},
		{items.SlotpRing, world.SLOT_RING}, {items.SlotpAmmo, world.SLOT_AMMO},
	} {
		if mask&candidate.mask != 0 {
			return candidate.slot
		}
	}
	if name == "hands" || name == "two-handed" {
		return world.SLOT_RIGHT
	}
	return world.SLOT_WHEREEVER
}

const (
	shortMissingCommandParam = "Command param required."
	longMissingCommandParam  = "Command requires param."
)

func expectedMissingCommandParam(words string) string {
	switch words {
	case "/c":
		return longMissingCommandParam
	case "/i", "/reload", "/raid":
		return shortMissingCommandParam
	}
	return ""
}

func classifyScriptClientFeedback(events []testclient.Event, words string, icons uint16, movement bool) (effect bool, feedback string) {
	started := false
	for _, e := range events {
		if e.Op == 0xA2 {
			if started && uint16(e.Value) != icons {
				effect = true
			}
			icons = uint16(e.Value)
		}
		switch {
		case e.Op == 0xB4 && e.Text == scriptCheckBeginMarker:
			started = true
		case e.Op == 0xB4 && e.Text == scriptCheckEndMarker:
			return effect, feedback
		case !started:
			continue
		case e.Op == 0xB4 && e.Class == byte(enums.MSG_STATUS_SMALL):
			feedback = strings.SplitN(e.Text, "\n", 2)[0]
		case e.Op == 0xB4 && e.Class == byte(enums.MSG_STATUS_CONSOLE_BLUE) &&
			(e.Text == shortMissingCommandParam || e.Text == longMissingCommandParam):
			feedback = e.Text
		case e.Op == 0xB4 && !(e.Class == byte(enums.MSG_STATUS_CONSOLE_RED) &&
			(e.Text == words || strings.HasPrefix(e.Text, words+" "))):
			effect = true
		case e.Op == 0x83:
			effect = effect || e.Value != uint32(enums.MAGIC_EFFECT_POFF)
		case !movement && (e.Op == 0x6A || e.Op == 0x6B):
			effect = effect || e.Thing != nil && e.Thing.Item != nil
		case !movement && e.Op == 0x6C:
			effect = true
		case slices.Contains([]byte{0x15, 0x6E, 0x70, 0x71, 0x72, 0x78, 0x79, 0x84, 0x85, 0x97, 0xAC, 0xB2}, e.Op):
			effect = true
		}
	}
	return effect, feedback
}

var luaErrorLocationPattern = regexp.MustCompile(`(?m)\.lua:\d+: ([^\n]+)`)

var luaAPIErrorPattern = regexp.MustCompile(`[\w.]+: lua function not implemented`)

func summarizeLuaDiagnostic(diagnostic string) string {
	if api := luaAPIErrorPattern.FindString(diagnostic); api != "" {
		return api
	}
	if match := luaErrorLocationPattern.FindStringSubmatch(diagnostic); len(match) != 0 {
		return "Lua: " + match[1]
	}
	return "Lua: " + strings.SplitN(diagnostic, "\n", 2)[0]
}
