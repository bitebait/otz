// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Standing NPCs are still unpushable. Monsters use their pushable flag and base speed.
func TestNPCIsNotPushable(t *testing.T) {
	s, cl := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		clockAt(g, 10000)
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		g.Scripts = commerceHooks{recScripts: s.scripts}
		at, to := pos(111, 105, 7), pos(111, 106, 7)
		id, loaded := g.CreateNPC(def.Key(), at)
		if id == 0 || !loaded {
			t.Fatalf("NPC not created: id=%d loaded=%v", id, loaded)
		}
		npc := g.CreatureByID(id)
		if npc == nil || npc.npc == nil || npc.walkDelay() > 0 {
			t.Fatalf("fixture: NPC expected stop (npc=%v)", npc != nil)
		}
		if npc.IsPushable() {
			t.Error("NPCs cannot be pushed")
		}
		mark := len(cl["Alice"].events())
		g.playerMoveCreature(alice.id, npc.id, at, to)
		if npc.Position() != at {
			t.Errorf("NPC left the place: %v", npc.Position())
		}
		wantEvents(t, "rejection", only(since(cl["Alice"], mark), "cancel:"), []string{"cancel:You cannot move this object."})
		withFlag(alice, enums.PlayerFlag_CanPushAllCreatures)
		g.playerMoveCreature(alice.id, npc.id, at, to)
		if npc.Position() != to {
			t.Errorf("with CanPushAllCreatures the push goes: NPC in %v, expected %v", npc.Position(), to)
		}
	})
}

type npcAppearanceHooks struct {
	commerceHooks
	context NPCActionContext
}

func (h *npcAppearanceHooks) RunNPCAction(_ *NPC, _ *Player, ctx NPCActionContext) (NPCState, bool) {
	h.context = ctx
	return ctx.State, true
}

func TestNPCReloadXMLResetDefaults(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	initial := write("guard.xml", `<npc name="Guard" script="guard.lua" attackable="1" walkable="1" speed="200" walkinterval="0" floorchange="1">
		<health now="80" max="120"/><look type="128"/>
		<voices><voice text="Old voice" margin="100000"/></voices>
		<parameters><parameter key="role" value="old"/></parameters>
		<interaction talkradius="5" idletime="2" idleinterval="0" defaultpublic="0">
			<interact event="onBusy"><response text="Old reply"/></interact>
		</interaction>
	</npc>`)
	broken := write("broken.xml", `<npc name="Invalid" attackable="1">`)
	valid := write("new-guard.xml", `<npc name="New Guard" script="guard.lua" attackable="1" walkable="1" walkinterval="2300">
		<health now="90" max="140"/><look type="130"/>
		<parameters><parameter key="role" value="new"/></parameters>
		<interaction talkradius="4" idletime="4" idleinterval="75">
			<interact event="onBusy"><response text="New reply"/></interact>
		</interaction>
	</npc>`)
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		path := initial
		var loadErr error
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) {
			def, _, err := datapack.LoadNpc(path, datapack.NpcOptions{})
			loadErr = err
			return def, err
		}
		loads, appears := 0, 0
		scriptLoads := true
		hooks := &npcAppearanceHooks{commerceHooks: commerceHooks{
			recScripts: e.s.scripts,
			load:       func(*NPC) bool { loads++; return scriptLoads },
			appear: func(n *NPC, c *Creature) {
				if c == &n.Creature {
					appears++
				}
			},
		}}
		g.Scripts = hooks
		id, _ := g.CreateNPC("guard", pos(107, 105, 7))
		if id == 0 || loadErr != nil {
			t.Errorf("creation of NPC: %v", loadErr)
			return
		}
		n := g.CreatureByID(id).npc
		checkDialogue := func(stage string, hearsAtThree bool, idleTime, idleInterval int32) {
			far, near := alice.Position(), pos(109, 105, 7)
			g.npcHear(n, &alice.Creature, enums.SPEAK_SAY, "far", far)
			state := n.states[alice.id]
			if got := state != nil && state.pending == "far"; got != hearsAtThree {
				t.Errorf("%s: heard the three tiles=%t, expected %t", stage, got, hearsAtThree)
			}
			g.npcHear(n, &alice.Creature, enums.SPEAK_SAY, "near", near)
			state = n.states[alice.id]
			if state == nil || state.pending != "near" {
				t.Errorf("%s: speaks to two unreceived tiles", stage)
				return
			}
			// Capture the context after the XML failure discards the responses.
			probe := datapack.NpcResponse{Function: true, Output: "test", Focus: 1, Topic: -1}
			g.npcRespond(n, alice, state, &probe, -1)
			if got := hooks.context; got.IdleTime != idleTime || got.IdleInterval != idleInterval {
				t.Errorf("%s: idle context %d / %d, expected %d / %d", stage, got.IdleTime, got.IdleInterval, idleTime, idleInterval)
			}
			state.lastInteraction = g.now() - 5001
			rolls := 0
			g.npcRandom = func(_, hi int32) int32 { rolls++; return hi }
			g.npcThink(n)
			wantRolls := 0
			if idleInterval != 0 {
				wantRolls = 1
			}
			if rolls != wantRolls || (n.states[alice.id] == nil) != (idleTime > 0) {
				t.Errorf("%s: rolls=%d, talk ended=%t", stage, rolls, n.states[alice.id] == nil)
			}
		}

		checkDialogue("initial XML", true, 2, 0)
		if value, ok := g.NPCParameter(n, "role"); !ok || value != "old" || !n.attackable() ||
			!n.IsWalkable() || len(n.responses) != 1 || n.responses[0].Public {
			t.Error("fixture XML initial lost parameters, flags or private response")
		}
		n.health, n.currentOutfit.LookType = 41, 129
		n.focus, n.idle, n.scriptedFocus, n.lastVoice = alice.id, false, true, 1
		n.interaction(alice.id).pending = "stale"
		n.waiting = []uint32{alice.id}

		path = broken
		g.reloadNPCs()
		if loadErr == nil || loads != 1 || appears != 1 {
			t.Errorf("invalid XML: error=%v, Lua loads=%d, appearances=%d", loadErr, loads, appears)
		}
		if n.name != "Guard" || n.health != 41 || n.healthMax != 120 || n.baseSpeed != 200 ||
			n.currentOutfit.LookType != 129 || !n.IsWalkable() || g.CreatureByID(id) != &n.Creature {
			t.Error("Invalid XML overwrite creature status prior to parse")
		}
		if value, ok := g.NPCParameter(n, "role"); ok || n.attackable() || n.walkTicks != 1500 || n.floorChange || n.eventWalk == 0 {
			t.Errorf("Invalid XML: parameter=%q, attackable=%t, step=%d / %t, event=%d",
				value, n.attackable(), n.walkTicks, n.floorChange, n.eventWalk)
		}
		if n.lastVoice != g.now() || n.focus != 0 || !n.idle || n.scriptedFocus ||
			len(n.states)+len(n.responses)+len(n.voices)+len(n.lists)+len(n.stateOrder)+len(n.waiting) != 0 {
			t.Error("Invalid XML retained focus, voice or dialogue data")
		}
		checkDialogue("invalid XML", false, 0, 300)
		state := n.interaction(alice.id)
		state.IsIdle, state.lastInteraction = false, g.now()
		g.npcThink(n)
		if n.focus != 0 {
			t.Error("Invalid XML withheld the automatic focus of the onBusy response")
		}

		path, scriptLoads = valid, false
		g.reloadNPCs()
		checkDialogue("valid XML with a Lua failure", true, 4, 75)
		if loadErr != nil || loads != 2 || appears != 1 || n.name != "New Guard" || n.walkTicks != 2300 || !n.attackable() {
			t.Error("a Lua failure must keep the new XML definition and suppress onCreatureAppear")
		}
		scriptLoads = true
		g.reloadNPCs()
		checkDialogue("valid reload", true, 4, 75)
		if value, ok := g.NPCParameter(n, "role"); !ok || value != "new" || loads != 3 || appears != 2 ||
			n.health != 90 || len(n.responses) != 1 || !n.responses[0].Public {
			t.Errorf("Restored XML: parameter=%q, Lua loads=%d, appearances=%d", value, loads, appears)
		}
	})
}

func TestNPCReloadPartialHealthAndLook(t *testing.T) {
	file := filepath.Join(t.TempDir(), "guard.xml")
	const root = `<npc name="Guard" script="guard.lua">`
	if err := os.WriteFile(file, []byte(root+`<health now="80" max="120"/>
		<look type="128" head="11" body="22" legs="33" feet="44" addons="3"/><look typeex="900"/>
	</npc>`), 0600); err != nil {
		t.Fatal(err)
	}
	original := enums.Outfit{LookType: 128, LookTypeEx: 900, LookHead: 11, LookBody: 22, LookLegs: 33, LookFeet: 44, LookAddons: 3}
	liveOutfit := enums.Outfit{LookType: 777, LookHead: 77}
	partial := original
	partial.LookType, partial.LookHead, partial.LookAddons = 130, 0, 0
	itemLook := original
	itemLook.LookTypeEx = 1452
	merged := original
	merged.LookType, merged.LookTypeEx, merged.LookHead, merged.LookFeet = 0, 1480, 0, 0

	type appearance struct {
		health, max        int32
		defaultOutfit, now enums.Outfit
	}
	inspect := func(n *NPC) appearance {
		return appearance{n.health, n.healthMax, n.defaultOutfit, n.currentOutfit}
	}
	cases := []struct {
		name, children string
		failLua        bool
		want           appearance
	}{
		{"missing elements", "", false, appearance{41, 133, original, liveOutfit}},
		{"partial look with a Lua failure", `<health now="52"/><look type="130" typeex="700" head="0" addons="0"/>`, true, appearance{52, 100, partial, partial}},
		{"typeex without type", `<health max="61"/><look typeex="1452" feet="1"/>`, false, appearance{100, 61, itemLook, itemLook}},
		{"empty elements", `<health/><look/>`, false, appearance{100, 100, original, original}},
		{"successive appearances", `<look type="233" head="0"/><look typeex="1480"/><look type="0" feet="0"/>`, false, appearance{41, 133, merged, merged}},
	}

	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) {
			def, _, err := datapack.LoadNpc(file, datapack.NpcOptions{})
			return def, err
		}
		var atLoad appearance
		failLua, loads, appears := false, 0, 0
		g.Scripts = commerceHooks{
			recScripts: s.scripts,
			load: func(n *NPC) bool {
				loads++
				atLoad = inspect(n)
				return !failLua
			},
			appear: func(n *NPC, c *Creature) {
				if c == &n.Creature {
					appears++
				}
			},
		}
		id, _ := g.CreateNPC("guard", pos(107, 105, 7))
		if id == 0 {
			t.Error("creation of NPC")
			return
		}
		n := g.CreatureByID(id).npc
		if got := inspect(n); got != (appearance{80, 120, original, original}) {
			t.Errorf("spawn with attributes: %+v", got)
		}
		for _, tc := range cases {
			if err := os.WriteFile(file, []byte(root+tc.children+`</npc>`), 0600); err != nil {
				t.Error(err)
				return
			}
			n.health, n.healthMax = 41, 133
			n.defaultOutfit, n.currentOutfit = original, liveOutfit
			failLua, loads, appears = tc.failLua, 0, 0
			g.reloadNPCs()
			if got := inspect(n); got != tc.want {
				t.Errorf("%s: after reload %+v, expected %+v", tc.name, got, tc.want)
			}
			wantAppears := 1
			if tc.failLua {
				wantAppears = 0
			}
			if loads != 1 || atLoad != tc.want || appears != wantAppears {
				t.Errorf("%s: loads=%d, on hook=%+v, appearances=%d", tc.name, loads, atLoad, appears)
			}
		}

		if err := os.WriteFile(file, []byte(root+`</npc>`), 0600); err != nil {
			t.Error(err)
			return
		}
		freshID, _ := g.CreateNPC("guard", pos(108, 105, 7))
		if freshID == 0 {
			t.Error("NPC creation without health/look")
			return
		}
		if got := inspect(g.CreatureByID(freshID).npc); got != (appearance{health: 1000, max: 1000}) {
			t.Errorf("Spawn without health/look: %+v", got)
		}
	})
}

func TestNPCReloadPartialRootAttributes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "guard.xml")
	write := func(body string) bool {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Error(err)
			return false
		}
		return true
	}
	if !write(`<npc name="Sentry" namedescription="a sentry" hidename="1" hidehealth="1"
		walkable="1" skull="4" shield="3" emblem="2" speed="200"/>`) {
		return
	}

	type attributes struct {
		name, description              string
		hideName, hideHealth, walkable bool
		skull                          enums.Skulls
		shield                         enums.PartyShields
		emblem                         enums.GuildEmblems
		speed                          uint32
	}
	read := func(n *NPC) attributes {
		return attributes{n.Name(), n.NameDescription(), n.HideName(), n.HideHealth(),
			n.IsWalkable(), n.skull, n.partyShield, n.guildEmblem, n.baseSpeed}
	}
	spawn := attributes{"Sentry", "a sentry", true, true, true, enums.SKULL_RED, enums.SHIELD_BLUE, enums.EMBLEM_RED, 200}
	broken := spawn
	broken.emblem = enums.EMBLEM_BLUE
	guard := broken
	guard.name, guard.description, guard.speed = "Guard", "Guard", 110
	customDesc := guard
	customDesc.description = ""
	cleared := attributes{speed: 110}
	cases := []struct {
		stage, xml          string
		want                attributes
		checkSharedWalkable bool
	}{
		{stage: "invalid XML", xml: `<npc name="Invalid">`, want: broken},
		{stage: "omitted attributes", xml: `<npc name="Guard"/>`, want: guard, checkSharedWalkable: true},
		{stage: "name omitted with an empty description", xml: `<npc namedescription="" nameDescription="ignored"/>`, want: customDesc},
		{stage: "name and description omitted", xml: `<npc/>`, want: guard},
		{stage: "explicit zero", xml: `<npc name="" hideName="0" hideHealth="0" walkable="0" skull="0" shield="0" emblem="0"/>`, want: cleared},
		{stage: "omission after zero", xml: `<npc/>`, want: cleared},
	}
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		var raw *datapack.NpcType
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) {
			def, _, err := datapack.LoadNpc(file, datapack.NpcOptions{})
			raw = def
			return def, err
		}
		id, _ := g.CreateNPC("guard", pos(107, 105, 7))
		if id == 0 {
			t.Error("creation of NPC")
			return
		}
		n := g.CreatureByID(id).npc
		if got := read(n); got != spawn {
			t.Errorf("spawn with attributes: %+v, expected %+v", got, spawn)
		}
		n.guildEmblem = broken.emblem
		for _, tc := range cases {
			if !write(tc.xml) {
				return
			}
			g.reloadNPCs()
			if got := read(n); got != tc.want {
				t.Errorf("%s: after reload %+v, expected %+v", tc.stage, got, tc.want)
			}
			if tc.checkSharedWalkable && raw.Walkable() {
				t.Error("the reload changed the shared definition")
			}
		}
		freshID, _ := g.CreateNPC("guard", pos(108, 105, 7))
		if freshID == 0 {
			t.Error("NPC creation with omitted attributes")
			return
		}
		if got := read(g.CreatureByID(freshID).npc); got != cleared {
			t.Errorf("spawn with omitted attributes: %+v, expected %+v", got, cleared)
		}
	})
}

func TestNPCReloadAutowalkNotice(t *testing.T) {
	dir := t.TempDir()
	npcDir := filepath.Join(dir, "npc")
	if err := os.Mkdir(npcDir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(npcDir, "guard.xml")
	write := func(xml string) bool {
		t.Helper()
		if err := os.WriteFile(file, []byte(xml), 0600); err != nil {
			t.Error(err)
			return false
		}
		return true
	}

	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		var key, liveName string
		var warnings []datapack.Warning
		var loadErr error
		g.NPCLoader = func(k, name string) (*datapack.NpcType, error) {
			key, liveName = k, name
			var def *datapack.NpcType
			def, warnings, loadErr = datapack.LoadNpcByName(k, datapack.NpcOptions{DataDir: dir, LiveName: name})
			return def, loadErr
		}
		check := func(stage string, n *NPC, previousName, name string, walkTicks uint32) {
			t.Helper()
			if loadErr != nil {
				t.Errorf("%s: Failed to load XML: %v", stage, loadErr)
				return
			}
			if key != "guard" || liveName != previousName {
				t.Errorf("%s: loader received (%q, %q), expected (%q, %q)", stage, key, liveName, "guard", previousName)
			}
			want := "[Notice - Npc::Npc] NPC Name: " + name + " - autowalk has been deprecated, use walkinterval."
			if len(warnings) != 1 || warnings[0].Msg != want {
				t.Errorf("%s: warnings=%v, expected [%q]", stage, warnings, want)
			}
			if n.Name() != name || n.walkTicks != walkTicks {
				t.Errorf("%s: NPC is named %q and %d ms interval, expected %q and %d ms", stage, n.Name(), n.walkTicks, name, walkTicks)
			}
		}

		if !write("<npc name=\"Sentinela\" autowalk=\"1\"/>") {
			return
		}
		id, loaded := g.CreateNPC("guard", pos(107, 105, 7))
		c := g.CreatureByID(id)
		if !loaded || c == nil || c.npc == nil {
			t.Errorf("CreateNPC initial failed: id %d, loaded %t, %v error", id, loaded, loadErr)
			return
		}
		check("initial CreateNPC", c.npc, "", "Sentinela", 2000)

		for _, tc := range []struct {
			stage, xml, previousName, name string
			walkTicks                      uint32
		}{
			{"omits name", "<npc autowalk=\"1\"/>", "Sentinela", "Sentinela", 2000},
			{"omits name again", "<npc autowalk=\"1\"/>", "Sentinela", "Sentinela", 2000},
			{"explicit empty name", "<npc name=\"\" autowalk=\"1\"/>", "Sentinela", "", 2000},
			{"omits after clearing", "<npc autowalk=\"1\"/>", "", "", 2000},
			{"explicit name and interval", "<npc name=\"Vigia\" autowalk=\"1\" walkinterval=\"500\"/>", "", "Vigia", 500},
			{"omits after rename", "<npc autowalk=\"1\"/>", "Vigia", "Vigia", 2000},
		} {
			if !write(tc.xml) {
				return
			}
			g.reloadNPCs()
			if g.CreatureByID(id) != c {
				t.Errorf("%s: Reload lost the %d instance", tc.stage, id)
				return
			}
			check(tc.stage, c.npc, tc.previousName, tc.name, tc.walkTicks)
		}

		newID, loaded := g.CreateNPC("guard", pos(108, 105, 7))
		newCreature := g.CreatureByID(newID)
		if !loaded || newID == id || newCreature == nil || newCreature.npc == nil {
			t.Errorf("CreateNPC with omitted name failed: id %d, loaded %t, %v error", newID, loaded, loadErr)
			return
		}
		check("CreateNPC with the name omitted", newCreature.npc, "", "", 2000)
	})
}

func TestNPCRemovedDuringShopCloseSkipsReload(t *testing.T) {
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		xmlLoads := 0
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) {
			xmlLoads++
			return def, nil
		}
		removedID, _ := g.CreateNPC(def.Key(), pos(109, 105, 7))
		remainingID, _ := g.CreateNPC(def.Key(), pos(109, 106, 7))
		if removedID == 0 || remainingID == 0 {
			t.Error("creation of NPCs")
			return
		}
		removed, remaining := g.CreatureByID(removedID).npc, g.CreatureByID(remainingID).npc
		buy, sell := ShopRef{Generation: 1, ID: 1}, ShopRef{Generation: 1, ID: 2}
		var events []string
		var loaded, appeared []*NPC
		g.Scripts = npcLifecycleHooks{
			commerceHooks: commerceHooks{
				recScripts: s.scripts,
				close: func(n *NPC, gotBuy, gotSell ShopRef) {
					if n != removed || gotBuy != buy || gotSell != sell {
						t.Error("Ref release from the wrong store")
					}
					events = append(events, "refs")
				},
				end: func(n *NPC, p *Player) {
					events = append(events, "EndTrade")
					if n != removed || p != alice || !g.RemoveCreature(&n.Creature) {
						t.Error("EndTrade did not remove its own NPC")
					}
				},
				load: func(n *NPC) bool {
					loaded = append(loaded, n)
					return true
				},
				appear: func(n *NPC, c *Creature) {
					if c == &n.Creature {
						appeared = append(appeared, n)
					}
				},
			},
			discard: func(n *NPC) {
				if n != removed {
					t.Error("discard of the wrong NPC")
				}
				events = append(events, "descarte")
			},
			reset: func() { events = append(events, "reset da VM") },
		}
		if !g.OpenShop(removed, alice.id, nil, buy, sell) {
			t.Error("the shop opened")
			return
		}
		xmlLoads = 0
		g.reloadNPCs()

		if want := []string{"refs", "EndTrade", "descarte", "reset da VM"}; !slices.Equal(events, want) {
			t.Errorf("closing and reset: %v, expected %v", events, want)
		}
		if !removed.IsRemoved() || g.CreatureByID(removedID) != nil || alice.shop != nil ||
			g.CreatureByID(remainingID) != &remaining.Creature {
			t.Error("removal should close the store and preserve the other NPC")
		}
		want := []*NPC{remaining}
		if xmlLoads != 1 || !slices.Equal(loaded, want) {
			t.Errorf("Second pass: XML loads=%d, reloaded scripts=%d, expected only the remaining NPC", xmlLoads, len(loaded))
		}
		if !slices.Equal(appeared, want) {
			t.Errorf("Second passage: appearances=%d, expected only the remaining NPC", len(appeared))
		}
	})
}

func TestNPCPlacementAndDiscard(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	s.do(func() {
		g := s.g
		isolated := s.tile(200, 200, 7, s.ids.ground)
		center := s.tile(210, 210, 7, s.ids.ground)
		neighbor := s.tile(211, 210, 7, s.ids.ground)
		isolated.ext, center.ext = &tileExt{house: &House{}}, &tileExt{house: &House{}}
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }

		var loadedNPC, appearedNPC *NPC
		var discarded []*NPC
		loadOK := true
		g.Scripts = npcLifecycleHooks{
			commerceHooks: commerceHooks{
				recScripts: s.scripts,
				load: func(n *NPC) bool {
					loadedNPC = n
					return loadOK
				},
				appear: func(n *NPC, c *Creature) {
					if c == &n.Creature {
						appearedNPC = n
					}
				},
			},
			discard: func(n *NPC) { discarded = append(discarded, n) },
		}
		checkDiscard := func(want int) {
			if len(discarded) != want || discarded[want-1] != loadedNPC {
				t.Errorf("NPC failed not to be discarded once: %v", discarded)
			}
			if _, reserved := g.usedAutoIDs[loadedNPC.autoID]; reserved || loadedNPC.id != 0 || loadedNPC.tile != nil {
				t.Error("NPC discarded still has AutoID reserved, UID published or Tile")
			}
		}

		if id, loaded := g.CreateNPC(def.Key(), isolated.pos); id != 0 || !loaded {
			t.Errorf("Neighborless house: id=%d, carried=%t", id, loaded)
		}
		checkDiscard(1)
		if appearedNPC != nil || g.Status.NpcsOnline() != 0 {
			t.Error("NPC no position appeared")
		}
		if id, loaded := g.CreateNPC(def.Key(), center.pos); id == 0 || !loaded || g.CreatureByID(id).tile != neighbor {
			t.Errorf("API did not use valid neighbor: id=%d, loaded=%t", id, loaded)
		}
		if len(discarded) != 1 || appearedNPC != loadedNPC {
			t.Error("API discarded the placed NPC or skipped appear")
		}

		if !g.PrepareNPC(def, isolated.pos, -1, position.NORTH) {
			t.Error("spawn preparation inside a house")
		}
		g.placePendingNPCs()
		if len(discarded) != 1 || loadedNPC.tile != isolated {
			t.Error("Forced spawn didn't stay in the central tile.")
		}
		if !g.PrepareNPC(def, position.New(220, 220, 7), -1, position.NORTH) {
			t.Error("spawn preparation without tile")
		}
		g.placePendingNPCs()
		checkDiscard(2)

		loadOK = false
		if id, loaded := g.CreateNPC(def.Key(), neighbor.pos); id != 0 || loaded {
			t.Errorf("script failure: id=%d, loaded=%t", id, loaded)
		}
		checkDiscard(3)
		if g.Status.NpcsOnline() != 2 {
			t.Errorf("Registered NPCs=%d, expected 2", g.Status.NpcsOnline())
		}
	})
}

func TestNPCIdleQueuePopsHead(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	for i, name := range []string{"Alice", "Beto", "Cris"} {
		s.store.add(name, s.record(uint32(i+1), position.New(uint16(105+i), 105, 7)))
		s.login(name, uint32(i+10))
	}
	s.do(func() {
		g := s.g
		a, b, c := g.PlayerByName("Alice").id, g.PlayerByName("Beto").id, g.PlayerByName("Cris").id
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		id, _ := g.CreateNPC(def.Key(), position.New(105, 106, 7))
		if id == 0 {
			t.Error("NPC creation")
			return
		}
		n := g.CreatureByID(id).npc
		n.responses = []datapack.NpcResponse{{Event: true, Inputs: []string{"onidle"}, Focus: 1, Topic: -1}}
		g.npcRandom = func(_, _ int32) int32 { return 0 }
		first, head, second := n.interaction(a), n.interaction(b), n.interaction(c)
		head.IsQueued, head.previous = true, "Beto"
		second.IsQueued, second.previous = true, "Cris"
		n.waiting = []uint32{1, b, c}

		g.npcThink(n)
		if first.IsIdle || n.states[a] != nil {
			t.Error("idle response executed should not cancel the closing already decided")
		}
		if head.IsQueued || head.previous != "Beto" || !second.IsQueued || second.lastInteraction != 0 || !slices.Equal(n.waiting, []uint32{c}) {
			t.Errorf("First up lined up %v, Beto queued=%t, Cris queued=%t", n.waiting, head.IsQueued, second.IsQueued)
		}
		g.npcRandom = func(_, hi int32) int32 { return hi }
		g.npcThink(n)
		if n.states[b] != nil || second.IsQueued || second.previous != "Cris" || len(n.waiting) != 0 {
			t.Errorf("second advance gave queue %v, Cris queued=%t", n.waiting, second.IsQueued)
		}

		g.npcThink(n)
		if n.states[c] != second || second.pending != "" || len(n.waiting) != 0 {
			t.Errorf("empty queue changed the active status of Cris: %v queue, pending %q", n.waiting, second.pending)
		}
	})
}

func TestPendingNPCsAppearBeforeStartup(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	a, invalid, b := position.New(105, 105, 7), position.New(200, 200, 7), position.New(110, 105, 7)
	var order []string
	s.do(func() {
		g := s.g
		g.Scripts = commerceHooks{
			recScripts: s.scripts,
			load: func(n *NPC) bool {
				order = append(order, "load")
				if n.id != 0 || n.tile != nil || g.Status.NpcsOnline() != 0 {
					t.Error("script loaded after publishing NPC")
				}
				return true
			},
			appear: func(n *NPC, c *Creature) {
				if &n.Creature != c {
					return
				}
				order = append(order, "appear")
				if n.id&npcRangeID == 0 || n.Position() != n.masterPos || g.CreatureByID(n.id) != c {
					t.Error("Appear without NPC registered in the position of your spawn")
				}
			},
		}
		g.AfterNPCStartup = func() { order = append(order, "raids/quests") }
		for _, pos := range []position.Position{a, invalid, b} {
			if !g.PrepareNPC(def, pos, -1, position.EAST) {
				t.Error("Preparation failed")
			}
		}
		g.SetGameStateNow(GAMESTATE_INIT)
		if want := []string{"load", "load", "load", "appear", "appear", "raids/quests"}; !slices.Equal(order, want) {
			t.Errorf("order=%v, expected %v", order, want)
		}
		if g.Status.NpcsOnline() != 2 || len(g.npcs) != 2 || g.npcs[0].Position() != a || g.npcs[1].Position() != b {
			t.Errorf("spawn after invalid position: %d NPCs registered", g.Status.NpcsOnline())
		}
	})
}

func runNPCInteractionScenario(t *testing.T, at position.Position, interval string, interaction string, check func(*Game, *NPC, *Player)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe.xml")
	xml := `<npc name="Probe" walkinterval="0"><interaction idleinterval="` + interval + `" defaultpublic="0">` + interaction + `</interaction></npc>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpc(path, datapack.NpcOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := newScenario(t, "maxMessageBuffer = 0\n")
	s.store.add("Alice", s.record(1, at))
	s.login("Alice", 1)
	s.do(func() {
		g := s.g
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		id, loaded := g.CreateNPC(def.Key(), position.New(110, 105, 7))
		if id == 0 || !loaded {
			t.Error("did not carry the probe NPC")
			return
		}
		check(g, g.CreatureByID(id).npc, g.PlayerByName("Alice"))
	})
}

func TestPlayerEntersNPCView(t *testing.T) {
	const xml = `
<interact event="onother">
	<keywords><text>onplayerenter</text></keywords>
	<response text="segunda entrada"/>
</interact>
<interact event="onplayerenter">
	<response text="entrou" public="0"><action name="topic" value="197"/></response>
</interact>
<interact keywords="onplayermove" topic="197"><response text="texto no movimento"/></interact>
<interact event="onplayermove"><response text="andou"/></interact>
<interact keywords="|*|;onplayerleave"><response text="curinga em evento"/></interact>
<interact event="onplayerleave"><response text="saiu"/></interact>`
	runNPCInteractionScenario(t, position.New(119, 105, 7), "0", xml, func(g *Game, n *NPC, p *Player) {
		for _, tc := range []struct {
			at   position.Position
			seen bool
		}{
			{position.New(102, 105, 7), true},
			{position.New(101, 105, 7), false},
			{position.New(110, 99, 7), true},
			{position.New(110, 98, 7), false},
			{position.New(110, 111, 7), true},
			{position.New(110, 112, 7), false},
			{position.New(110, 105, 6), false},
			{position.New(110, 105, 8), false},
		} {
			if got := npcCanSee(n, tc.at); got != tc.seen {
				t.Errorf("%v vision=%t, expected %t", tc.at, got, tc.seen)
			}
		}
		if state := n.states[p.id]; state != nil && state.last != nil {
			t.Errorf("off-limit appearance executed %q", state.last.Output)
		}
		for _, step := range []struct {
			x     uint16
			reply string
			topic int32
		}{
			{118, "entrou", 197},
			{117, "texto no movimento", -1},
			{118, "andou", -1},
			{119, "saiu", -1},
		} {
			at := position.New(step.x, 105, 7)
			g.moveCreatureTile(&p.Creature, &p.Creature, p.tile, g.Map.TileAt(at), false)
			if p.Position() != at {
				t.Errorf("position=%v, expected %v", p.Position(), at)
			}
			state := n.states[p.id]
			if state == nil || state.last == nil {
				t.Errorf("x=%d: missing reply %q", step.x, step.reply)
				continue
			}
			if state.last.Output != step.reply || state.Topic != step.topic {
				t.Errorf("x=%d: response/topic=%q / %d, expected %q / %d", step.x, state.last.Output, state.Topic, step.reply, step.topic)
			}
		}
	})
}

func TestSpeechPrecedenceAndFallback(t *testing.T) {
	const xml = `
<interact keywords="ola" focus="1">
	<response text="saudacao">
		<interact event="ordem"><response text="sub-resposta"/></interact>
		<interact event="outro">
			<keywords><text>fallback</text></keywords>
			<response text="segunda entrada da sub-resposta"/>
		</interact>
	</response>
</interact>
<interact keywords="ordem"><response text="texto global"/></interact>
<interact keywords="principal"><keywords><text>fallback</text></keywords><response text="fallback global"/></interact>
<interact event="duelo"><response text="evento concorrente"/></interact>
<interact keywords="duelo"><response text="texto concorrente"/></interact>
<interact event="evento"><response text="apenas evento"/></interact>`
	runNPCInteractionScenario(t, position.New(111, 105, 7), "0", xml, func(g *Game, n *NPC, p *Player) {
		say := func(speech, want string) {
			g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", speech)
			state := n.states[p.id]
			if state == nil || state.pending != speech {
				t.Errorf("This is %q. He didn't make it to NPC.", speech)
				return
			}
			g.npcThink(n)
			if state == nil || state.last == nil {
				t.Errorf("%q: missing reply %q", speech, want)
				return
			}
			if got := state.last.Output; got != want {
				t.Errorf("%q: %q response, expected %q", speech, got, want)
			}
		}
		say("ola", "saudacao")
		say("Ordem", "sub-resposta")
		n.interaction(p.id).IsIdle = true
		say("ola", "saudacao")
		say("fallback", "fallback global")
		say("duelo", "texto concorrente")
		say("evento", "apenas evento")
	})
}

func TestIdleUsesFirstEventEntry(t *testing.T) {
	const xml = `
<interact event="onother"><keywords><text>onidle</text></keywords><response text="segunda entrada"/></interact>
<interact keywords="onidle"><response text="fala"/></interact>
<interact event="onidle" topic="42"><response text="primeira resposta"/></interact>
<interact event="onidle"><keywords><text>onother</text></keywords><response text="segunda resposta"/></interact>`
	runNPCInteractionScenario(t, position.New(111, 105, 7), "1", xml, func(g *Game, n *NPC, p *Player) {
		g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", "no response")
		for i, want := range []string{"primeira resposta", "segunda resposta"} {
			var bounds [][2]int32
			g.npcRandom = func(lo, hi int32) int32 {
				bounds = append(bounds, [2]int32{lo, hi})
				if len(bounds) == 1 {
					return 0
				}
				return int32(i)
			}
			g.npcThink(n)
			if !slices.Equal(bounds, [][2]int32{{0, 10000000}, {0, 1}}) {
				t.Errorf("Draws=%v, expected idle scroll and two candidates", bounds)
			}
			state := n.states[p.id]
			if state == nil || state.last == nil || state.last.Output != want {
				t.Errorf("draw %d: missing %q", i, want)
			}
		}
	})
}

func TestNPCChannelUsesSameFloor(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(106, 105, 7)))
	s.login("Alice", 10)
	def := loadCommerceNPC(t)
	s.do(func() {
		g, p := s.g, s.g.PlayerByName("Alice")
		r := &npcChannelRecorder{recScripts: s.scripts}
		g.Scripts = r
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		same, sameOK := g.CreateNPC("the player's step", position.New(105, 105, 7))
		above, aboveOK := g.CreateNPC("andar superior", position.New(105, 105, 6))
		if !sameOK || !aboveOK {
			t.Errorf("create NPCs: even=%t, up=%t", sameOK, aboveOK)
			return
		}
		n, other := g.CreatureByID(same).npc, g.CreatureByID(above).npc
		g.PlayerSay(p.id, 0, enums.SPEAK_PRIVATE_PN, "", "hello")
		g.PlayerCloseNPCChannel(p.id)
		if n.interaction(p.id).pending != "hello" || other.interaction(p.id).pending != "" {
			t.Error("XML conversation overstepped the floor or stopped arriving at the local NPC")
		}
		if want := []*NPC{n}; !slices.Equal(r.heard, want) || !slices.Equal(r.closed, want) {
			t.Errorf("channel callbacks: %v speaking, %v closing, expected %v", r.heard, r.closed, want)
		}
	})
}

func TestNPCZeroIntervalSchedulesWithoutStep(t *testing.T) {
	s, _ := moveScenario(t)
	file := filepath.Join(t.TempDir(), "Stationary.xml")
	if err := os.WriteFile(file, []byte(`<npc name="Stationary" speed="200" walkinterval="0" walkradius="3"/>`), 0600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpc(file, datapack.NpcOptions{})
	if err != nil || def.WalkTicks() != 0 {
		t.Fatalf("NPC zero: %v (%v)", def, err)
	}
	s.must(func() {
		g := s.g
		clockAt(g, 500)
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		start := pos(107, 105, 7)
		id, ok := g.CreateNPC(def.Key(), start)
		if !ok {
			t.Error("NPC not placed")
			return
		}
		npc := g.CreatureByID(id)
		g.npcThink(npc.npc)
		if npc.eventWalk == 0 {
			t.Error("onThink didn't schedule with zero interval")
		}
		npc.stopEventWalk()
		g.checkCreatureWalk(id)
		if npc.Position() != start || npc.eventWalk != 0 {
			t.Errorf("NPC without follow should stay in %v after verification: %v, event=%d", start, npc.Position(), npc.eventWalk)
		}
		if !g.NPCFollow(npc.npc, s.pl("Alice").id) {
			t.Error("selfFollow did not select Alice")
		}
		g.npcThink(npc.npc)
		if npc.eventWalk == 0 {
			t.Error("follow did not schedule with zero interval")
		}
		if dir, ok := npc.nextStep(); !ok || dir != position.EAST {
			t.Errorf("Control follow: %v direction, step=%t", dir, ok)
		}
		npc.stopEventWalk()
	})
}

func TestReloadPreservesBaseFollow(t *testing.T) {
	requireReference(t)
	cityguard, _, err := datapack.LoadNpcByName("cityguard", datapack.NpcOptions{DataDir: dataRoot})
	if err != nil || cityguard == nil {
		t.Fatalf("cityguard original: %v", err)
	}
	for _, tc := range []struct {
		name string
		def  *datapack.NpcType
	}{{"cityguard (walkinterval 0)", cityguard}, {"NPC with a positive walk interval", loadCommerceNPC(t)}} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				n := npcAt(t, g, tc.def, pos(104, 105, 7))
				e.vs.drain()
				if !g.NPCFollow(n, alice.id) {
					t.Fatal("fixture: follow Alice")
				}
				n.forceFollowUpdate, n.followTicks = true, 1500
				route, event, start := slices.Clone(n.walkDirs), n.eventWalk, n.Position()
				if len(route) < 4 || event == 0 {
					t.Fatalf("fixture: route with %d steps and %d event", len(route), event)
				}
				g.reloadNPCs()
				if n.followed != &alice.Creature || !slices.Equal(n.walkDirs, route) || !n.hasFollowPath || !n.updatingFollowPath || !n.forceFollowUpdate ||
					n.followTicks != 1500 || n.eventWalk != event {
					t.Errorf("reload keeps the base follow: followed=%v route=%d→%d hasFollowPath=%v isUpdatingPath=%v force=%v accumulator=%d event %d→%d",
						n.followed == &alice.Creature, len(route), len(n.walkDirs), n.hasFollowPath, n.updatingFollowPath, n.forceFollowUpdate, n.followTicks, event, n.eventWalk)
				}
				e.vs.advance(1000)
				if n.Position() == start || len(n.walkDirs) >= len(route) {
					t.Errorf("the preserved step event walks the route after the reload: in %v (outside %v), %d from %d steps remaining", n.Position(), start, len(n.walkDirs), len(route))
				}
			})
		})
	}
}

func TestReloadAppearStartsWalkBeforeIdleTimer(t *testing.T) {
	requireReference(t)
	e := stateScenario(t, "", time.Unix(10, 0))
	cityguard, _, err := datapack.LoadNpcByName("cityguard", datapack.NpcOptions{DataDir: dataRoot})
	if err != nil || cityguard == nil || cityguard.WalkTicks() != 0 {
		t.Fatalf("fixture: cityguard with zero walk interval, err %v", err)
	}
	def := loadCommerceNPC(t)
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		start := pos(108, 105, 7)
		n := npcAt(t, g, cityguard, start)
		if def.WalkTicks() == 0 || n.eventWalk != 0 || n.walkDelay() > 0 {
			t.Fatalf("fixture: new interval %d, current event %d, delay %d", def.WalkTicks(), n.eventWalk, n.walkDelay())
		}
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		var called bool
		g.Scripts = commerceHooks{recScripts: e.s.scripts, appear: func(got *NPC, c *Creature) {
			if got != n || c != &n.Creature || called {
				return
			}
			called = true
			idleEvent := n.eventWalk
			if !g.NPCFollow(n, alice.id) {
				t.Fatal("selfFollow failed")
			}
			if idleEvent != 0 || n.Position() != pos(109, 105, 7) {
				t.Errorf("onCreatureAppear must run before idle walk scheduling and selfFollow step immediately: prior event %d, pos %v, route %v", idleEvent, n.Position(), n.walkDirs)
			}
		}}
		g.reloadNPCs()
		if !called {
			t.Fatal("reload did not call NPC appear")
		}
		if n.eventWalk == 0 {
			t.Error("after callback the reload still sets the idle walk (walkTicks > 0)")
		}
	})
}

func TestNPCAppearOrderSpawnVersusReload(t *testing.T) {
	requireReference(t)
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g := s.g
		var spawnEvent, reloadEvent uint32
		var reloadCalls int
		var spawned *NPC
		g.Scripts = commerceHooks{recScripts: s.scripts, appear: func(n *NPC, c *Creature) {
			if c != &n.Creature {
				return
			}
			if spawned == nil {
				spawnEvent = uint32(n.eventWalk)
				return
			}
			reloadCalls++
			reloadEvent = uint32(n.eventWalk)
		}}
		n := npcAt(t, g, def, pos(104, 105, 7))
		spawned = n
		if spawnEvent == 0 {
			t.Errorf("in spawn the step event is armed before the script: %d event in callback", spawnEvent)
		}
		n.stopEventWalk()
		g.reloadNPCs()
		if reloadCalls != 1 || reloadEvent != 0 || n.eventWalk == 0 {
			t.Errorf("on reload the script runs before the step event: calls=%d, callback event=%d, later event=%d", reloadCalls, reloadEvent, n.eventWalk)
		}
		g.Scripts = commerceHooks{recScripts: s.scripts, load: func(*NPC) bool { return false }, appear: func(*NPC, *Creature) { reloadCalls++ }}
		n.stopEventWalk()
		g.reloadNPCs()
		if reloadCalls != 1 || n.eventWalk == 0 {
			t.Errorf("script that does not load: appear called %d over time, %d step event (expected 0 new calls and armed event)", reloadCalls-1, n.eventWalk)
		}
		cityguard, _, err := datapack.LoadNpcByName("cityguard", datapack.NpcOptions{DataDir: dataRoot})
		if err != nil || cityguard == nil || cityguard.WalkTicks() != 0 {
			t.Fatalf("fixture: cityguard without walking: %v", err)
		}
		g.Scripts = commerceHooks{recScripts: s.scripts}
		quiet := npcAt(t, g, cityguard, pos(105, 105, 7))
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return cityguard, nil }
		quiet.stopEventWalk()
		g.reloadNPCs()
		if quiet.eventWalk != 0 {
			t.Errorf("walkinterval 0: the reload does not arm the step event: %d", quiet.eventWalk)
		}
	})
}

func TestReloadXMLFailureStillArmsWalk(t *testing.T) {
	file := filepath.Join(t.TempDir(), "guard.xml")
	if err := os.WriteFile(file, []byte(`<npc name="Guard" speed="200" walkinterval="0" floorchange="1"/>`), 0600); err != nil {
		t.Fatal(err)
	}
	loadGuard := func(string, string) (*datapack.NpcType, error) {
		def, _, err := datapack.LoadNpc(file, datapack.NpcOptions{})
		return def, err
	}
	guard, err := loadGuard("", "")
	if err != nil || guard == nil || guard.WalkTicks() != 0 || !guard.FloorChange() {
		t.Fatalf("fixture: guard with walkinterval=0 and floorchange=1: %v", err)
	}
	empty := t.TempDir()
	for _, tc := range []struct {
		name   string
		loader func(string, string) (*datapack.NpcType, error)
	}{
		{"empty data directory", func(name, liveName string) (*datapack.NpcType, error) {
			def, _, err := datapack.LoadNpcByName(name, datapack.NpcOptions{DataDir: empty, LiveName: liveName})
			return def, err
		}},
		{"loader without a definition", func(string, string) (*datapack.NpcType, error) { return nil, nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				s, g := e.s, e.s.g
				center := s.tile(180, 180, 7, s.ids.ground)
				north := s.tile(180, 179, 7, s.ids.ground)
				n := npcAt(t, g, guard, center.pos)
				if n.eventWalk != 0 || n.walkTicks != 0 {
					t.Fatalf("fixture: walkless guard: %d event, walkTicks %d", n.eventWalk, n.walkTicks)
				}
				checkTransitions := func(stage string, want bool) {
					for _, transition := range []struct {
						name string
						flag TileFlags
					}{{"escada", TILESTATE_FLOORCHANGE}, {"teleporte", TILESTATE_TELEPORT}} {
						north.SetFlag(transition.flag)
						if got := n.allowsIdleWalkTransition(north); got != want {
							t.Errorf("%s: NPC permission for %s=%t, expected %t", stage, transition.name, got, want)
						}
						if dir, ok := g.npcWalkStep(n); ok {
							t.Errorf("%s: %v step on %s should be refused", stage, dir, transition.name)
						}
						north.ResetFlag(transition.flag)
					}
				}
				checkTransitions("before the failure", true)

				g.NPCLoader = tc.loader
				g.reloadNPCs()
				if n.eventWalk == 0 || n.walkTicks != 1500 {
					t.Errorf("The faulty charge weapons the event and restores the 1500 range ms: %d event, walkTicks %d", n.eventWalk, n.walkTicks)
				}
				checkTransitions("after the failure", false)
				if dir, ok := g.npcWalkStep(n); !ok || dir != position.NORTH {
					t.Errorf("after failure, common floor to the north should allow a step: %v, %t", dir, ok)
				}

				event := n.eventWalk
				g.NPCLoader = loadGuard
				g.reloadNPCs()
				if n.walkTicks != 0 || n.eventWalk != event {
					t.Errorf("with XML back: walkTicks %d (expected 0), %d → %d event (expected the same)", n.walkTicks, event, n.eventWalk)
				}
				checkTransitions("with the XML back", true)
			})
		})
	}
}

func TestNPCPublicSpeechReachesPlayersAndIsIgnoredByNPCs(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	def := loadCommerceNPC(t)
	e.s.must(func() {
		g := e.s.g
		g.Scripts = npcSayHooks{
			commerceHooks: commerceHooks{recScripts: e.s.scripts},
			say: func(*NPC, *Creature, enums.SpeakClasses, string) {
				t.Error("NPC speech triggered an NPC speech callback")
			},
		}
		speaker := placeShopNPC(t, g, def)
		if speaker == nil {
			return
		}
		if id, _ := g.CreateNPC(def.Key(), pos(111, 106, 7)); id == 0 {
			t.Error("listener NPC placement failed")
			return
		}
		alice, bob := e.cl["Alice"], e.cl["Bob"]
		aliceMark, bobMark := len(alice.events()), len(bob.events())
		g.NPCSay(speaker, "{Hello} there", enums.SPEAK_SAY, 0)
		want := []string{"say:" + speaker.Name() + ":1:Hello there@109,105,7"}
		wantEvents(t, "Alice heard public speech", only(since(alice, aliceMark), "say:"), want)
		wantEvents(t, "Bob heard public speech", only(since(bob, bobMark), "say:"), want)
	})
}

func TestNPCSpeechAndIdle(t *testing.T) {
	runNPCInteractionScenario(t, pos(111, 105, 7), "-1", "", func(g *Game, n *NPC, p *Player) {
		state := n.interaction(p.id)
		g.npcHear(n, &p.Creature, enums.SPEAK_SAY, "oi", pos(111, 105, 8))
		if state.pending != "" {
			t.Error("NPC received speech from another floor")
		}
		g.npcHear(n, &p.Creature, enums.SPEAK_SAY, "oi", p.Position())
		if state.pending != "oi" {
			t.Error("NPC didn't get speech on the same floor")
		}
		g.npcRandom = func(_, hi int32) int32 {
			t.Error("negative idle range should not draw response")
			return hi
		}
		g.npcThink(n)
	})
}
