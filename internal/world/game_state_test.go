// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestCleanMapMarkedLog(t *testing.T) {
	for _, tc := range []struct {
		name       string
		storeTrash bool
		marked     int
		want       string
	}{
		{"tracking disabled", false, 0, ""},
		{"no marked tiles", true, 0, " (0 were marked)"},
		{"one marked tile", true, 1, " (1 was marked)"},
		{"several marked tiles", true, 3, " (3 were marked)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs logBuf
			g := NewGame(nil, slog.New(slog.NewTextHandler(&logs, nil)))
			g.Config = testConfig(t, fmt.Sprintf("storeTrash = %t", tc.storeTrash))
			g.Now = func() int64 { return 1700000000000 }
			g.trashTiles = make([]position.Position, tc.marked)
			for i := range g.trashTiles {
				g.trashTiles[i] = pos(uint16(100+i), 100, 7)
			}
			g.CleanMap()
			want := "> CLEAN: Removed 0 items from 0 tiles" + tc.want + " in 0 seconds."
			if got := logs.lines(); !slices.Equal(got, []string{want}) {
				t.Errorf("clean log = %q, want %q", got, want)
			}
		})
	}
}

func TestReloadPartUnsupportedNotice(t *testing.T) {
	const notice = "[Notice - Game::reloadInfo] Reload type is not supported."
	for _, tc := range []struct {
		name string
		kind ReloadKind
		done bool
		want string
	}{
		{"items", RELOAD_ITEMS, true, notice},
		{"outfits", RELOAD_OUTFITS, true, notice},
		{"weapons", RELOAD_WEAPONS, true, notice},
		{"vocations unavailable", RELOAD_VOCATIONS, false, notice},
		{"unknown type", 9, false, "[Warning - Game::reloadInfo] Reload type not found."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs logBuf
			g := NewGame(nil, slog.New(slog.NewTextHandler(&logs, nil)))
			if got := g.reloadPart(tc.kind); got != tc.done {
				t.Errorf("reload result = %t, want %t", got, tc.done)
			}
			if got := logs.lines(); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("reload log = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCleanTileCountsOnlyEffectiveRemovals(t *testing.T) {
	g := houseDoorGame(t, houseDoorCatalog(t, `<item id="2589"><attribute key="type" value="depot"/><attribute key="moveable" value="1"/></item>`))
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	p := pos(100, 100, 7)
	if err := g.LoadTile(p, 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
		t.Fatal(err)
	}
	tile := g.Map.TileAt(p)
	sword1, depot, sword2 := mustItem(t, g, 2376, 1), mustItem(t, g, uint16(enums.ITEM_LOCKER), 0), mustItem(t, g, 2376, 1)
	for _, it := range []*Item{sword1, depot, sword2} {
		tile.InternalAddItem(it)
	}
	if !depot.IsDepot() || !depot.IsMoveable() || !sword1.IsMoveable() {
		t.Fatalf("fixture: depot=%v moveable=%v moveable sword=%v", depot.IsDepot(), depot.IsMoveable(), sword1.IsMoveable())
	}
	if got := g.cleanTileItems(tile); got != 2 {
		t.Errorf("cleanTileItems = %d, expected 2 (two swords; depot refusal does not count)", got)
	}
	if !sword1.IsRemoved() || !sword2.IsRemoved() || depot.IsRemoved() || len(tile.Items()) != 1 || tile.Items()[0] != depot {
		t.Error("only the swords come out; the depot refused remains in the tile")
	}
}

type creatureRemovalHooks struct {
	*recScripts
	count uint64
}

func (s *creatureRemovalHooks) ItemMoveCallbackCount() uint64 { return s.count }

func TestHouseCleanTile(t *testing.T) {
	g := houseDoorGame(t, houseDoorCatalog(t, ""))
	g.Scripts = &creatureRemovalHooks{recScripts: &recScripts{}}
	tile := newTile(pos(100, 100, 7), true, nil)
	var kept []*Item
	for i := range 8 {
		it := mustItem(t, g, 2376, 1)
		if i >= 4 {
			it.attrs.SetBool("scriptprotected", true)
			kept = append([]*Item{it}, kept...)
		}
		tile.InternalAddItem(it)
	}
	evaluations := make(map[*Item]int)
	if got := g.cleanTileItemsMatching(tile, func(it *Item) bool {
		evaluations[it]++
		return it.cleanableFromTile()
	}); got != 4 {
		t.Errorf("items removed = %d, expected 4", got)
	}
	for i, it := range kept {
		if got := evaluations[it]; got != 1 {
			t.Errorf("protected item %d evaluated %d times, expected 1", i, got)
		}
	}
	if !slices.Equal(tile.Items(), kept) {
		t.Error("the identity and order of the protected items must be preserved")
	}
}

func TestHouseCleanTileRevisitsAfterCallbacks(t *testing.T) {
	g := houseDoorGame(t, houseDoorCatalog(t, ""))
	tile := newTile(pos(100, 100, 7), true, nil)
	last, first, prior := mustItem(t, g, 2376, 1), mustItem(t, g, 2376, 1), mustItem(t, g, 2376, 1)
	prior.attrs.SetBool("scriptprotected", true)
	for _, it := range []*Item{last, first, prior} {
		tile.InternalAddItem(it)
	}
	var removed []*Item
	hooks := &creatureRemovalHooks{recScripts: &recScripts{}}
	hooks.onItemMove = func(_ *Creature, it *Item, _ *Tile, add bool) uint32 {
		if !add {
			hooks.count++
			removed = append(removed, it)
			if it == first {
				prior.attrs.Erase("scriptprotected")
			}
		}
		return 1
	}
	g.Scripts = hooks
	if got := g.cleanTileItems(tile); got != 3 || !slices.Equal(removed, []*Item{first, prior, last}) {
		t.Errorf("the change by callback should anticipate the removal of the previous item, total = %d", got)
	}
}

func TestPlayerSpeechAndEditableTextLimits(t *testing.T) {
	s, cl := moveScenario(t)
	accepted, ignored := strings.Repeat("a", 100), strings.Repeat("b", 101)
	s.store.add(accepted, s.record(3, pos(110, 104, 7)))
	s.store.add(ignored, s.record(4, pos(110, 104, 7)))
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		clockAt(g, 10_000)
		// The protocol enforces the 255-byte limit before World dispatch.
		message := strings.Repeat("a", 253) + "é"
		start := mark(cl["Bob"])
		g.PlayerSay(alice.id, 0, enums.SPEAK_SAY, "", message)
		g.PlayerSay(alice.id, 0, enums.SPEAK_PRIVATE, "Bob", message)
		want := []string{
			fmt.Sprintf("say:Alice:%d:%s@110,105,7", enums.SPEAK_SAY, message),
			fmt.Sprintf("say:Alice:%d:%s@nil", enums.SPEAK_PRIVATE, message),
		}
		if got := only(since(cl["Bob"], start), "say:"); !slices.Equal(got, want) {
			t.Errorf("say/PM: expected both messages intact at 255 bytes; got %v", got)
		}

		letter := equip(t, g, alice, SLOT_LEFT, 2597, 1)
		limit := letter.Type().MaxTextLen
		if limit < 2 {
			t.Errorf("invalid writable item limit %d", limit)
			return
		}
		alice.setWriteItem(letter, limit)
		_, window, _ := alice.getWriteItem()
		text := strings.Repeat("a", int(limit)-2) + "é"
		g.PlayerWriteItem(alice.id, window+1, text)
		g.PlayerWriteItem(alice.id, window, text+"a")
		if letter.text() != "" {
			t.Error("stale or oversized write changed the item")
		}
		g.PlayerWriteItem(alice.id, window, text)
		if letter.text() != text {
			t.Error("item did not keep exactly the allowed number of bytes")
		}
		g.PlayerWriteItem(alice.id, window, "replay")
		if letter.text() != text {
			t.Error("replayed item window overwrote the text")
		}

		house := &House{g: g, owner: alice.guid}
		alice.setEditHouse(house, GuestList)
		_, window, _ = alice.getEditHouse()
		list := accepted + "\n" + ignored
		g.PlayerUpdateHouseWindow(alice.id, 1, window, "wrong list")
		g.PlayerUpdateHouseWindow(alice.id, 0, window+1, "stale")
		if house.guestList.raw != "" {
			t.Error("invalid house window changed the guest list")
		}
		g.PlayerUpdateHouseWindow(alice.id, 0, window, list)
		g.PlayerUpdateHouseWindow(alice.id, 0, window, "replay")
		if _, ok := house.guestList.players[3]; !ok || len(house.guestList.players) != 1 ||
			house.guestList.raw != list {
			t.Error("house must keep the raw list, applying only the 100-byte entry")
		}
	})
}

func TestPlayerWriteItemClearsTypeDefaults(t *testing.T) {
	catalog := loadItemXMLFixture(t, `<item id="2597" name="letter">
		<attribute key="text" value="Printed letter"/>
		<attribute key="date" value="123"/>
	</item><item id="2598" name="letter"/>`)
	g := NewGame(catalog, nil)
	p := g.newPlayer("Alice", nil)
	at := pos(100, 100, 7)
	tile := newTile(at, true, nil)
	g.SetTile(at.X, at.Y, at.Z, tile)
	tile.InternalAddItem(mustItem(t, g, 351, 1))
	if !g.placeCreature(&p.Creature, at, true) {
		t.Fatal("could not place the writer")
	}
	for _, tc := range []struct {
		id           uint16
		keepOverride bool
	}{{2597, true}, {2598, false}} {
		letter := mustItem(t, g, tc.id, 1)
		tile.InternalAddItem(letter)
		letter.attrs.SetString("text", "Handwritten letter")
		letter.attrs.SetString("writer", p.Name())
		letter.attrs.SetInt("date", 456)
		p.setWriteItem(letter, 100)
		_, window, _ := p.getWriteItem()
		g.PlayerWriteItem(p.id, window, "")
		if letter.Text() != "" || letter.Writer() != "" || letter.Date() != 0 {
			t.Errorf("item %d retained writing or revealed a default", tc.id)
		}
		if letter.attrs.HasString("text") != tc.keepOverride || letter.attrs.HasInt("date") != tc.keepOverride || letter.attrs.HasString("writer") {
			t.Errorf("item %d stored the wrong overrides", tc.id)
		}
	}
}

type fullReloadCatalogs struct{ fakeReloader }

func (fullReloadCatalogs) Monsters() (*datapack.Monsters, bool) { return &datapack.Monsters{}, true }
func (fullReloadCatalogs) Raids() (*datapack.Raids, bool)       { return &datapack.Raids{}, true }

func TestStateReloadInfoSchedulesModsAndAll(t *testing.T) {
	allScripts := []ReloadKind{
		RELOAD_ACTIONS, RELOAD_CREATUREEVENTS, RELOAD_GLOBALEVENTS, RELOAD_MOVEEVENTS,
		RELOAD_SPELLS, RELOAD_TALKACTIONS, RELOAD_MODS,
	}
	tests := []struct {
		name       string
		kind       ReloadKind
		failedPart ReloadKind
		scripts    []ReloadKind
		message    string
	}{
		{"mods", RELOAD_MODS, 0, []ReloadKind{RELOAD_MODS}, "Reloaded successfully."},
		{"all succeed", RELOAD_ALL, 0, allScripts, "Reloaded successfully."},
		{"all with failed actions", RELOAD_ALL, RELOAD_ACTIONS, allScripts, "Failed to reload some parts."},
		{"groups", RELOAD_GROUPS, 0, []ReloadKind{RELOAD_MODS}, "Failed to reload."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(0, 0).UTC())
			e.s.must(func() {
				g := e.s.g
				g.Reloader = &fullReloadCatalogs{fakeReloader: fakeReloader{
					channels: &datapack.Channels{}, chOK: true,
					quests: &datapack.Quests{}, qOK: true,
					stages: &datapack.Stages{}, sOK: true,
					vocs: g.Vocations, vOK: true,
				}}
				e.h.reloadOK = map[ReloadKind]bool{tc.failedPart: false}
				if !g.ReloadInfo(tc.kind, g.PlayerByName("Alice").ID()) {
					t.Errorf("ReloadInfo(%d) rejected a supported kind", tc.kind)
					return
				}
				e.vs.advance(49)
				if len(e.h.reloaded) != 0 || e.text("Alice", enums.MSG_STATUS_CONSOLE_BLUE, tc.message) {
					t.Error("reload ran before its scheduled time")
				}
				e.vs.advance(1)
				if !slices.Equal(e.h.reloaded, tc.scripts) {
					t.Errorf("reloaded %v, want %v", e.h.reloaded, tc.scripts)
				}
				if !e.text("Alice", enums.MSG_STATUS_CONSOLE_BLUE, tc.message) || e.text("Bob", enums.MSG_STATUS_CONSOLE_BLUE, tc.message) {
					t.Errorf("expected only the requester to receive %q", tc.message)
				}
			})
		})
	}
}

func TestReloadRunsModsOnceAfterScripts(t *testing.T) {
	allScripts := []ReloadKind{
		RELOAD_ACTIONS, RELOAD_CREATUREEVENTS, RELOAD_GLOBALEVENTS,
		RELOAD_MOVEEVENTS, RELOAD_SPELLS, RELOAD_TALKACTIONS, RELOAD_MODS,
	}
	tests := []struct {
		name     string
		kind     ReloadKind
		modsFail bool
		wantOK   bool
		want     []ReloadKind
	}{
		{"all", RELOAD_ALL, false, false, allScripts},
		{"all with failed mods", RELOAD_ALL, true, false, allScripts},
		{"actions", RELOAD_ACTIONS, false, true, []ReloadKind{RELOAD_ACTIONS, RELOAD_MODS}},
		{"actions with failed mods", RELOAD_ACTIONS, true, true, []ReloadKind{RELOAD_ACTIONS, RELOAD_MODS}},
		{"mods", RELOAD_MODS, false, true, []ReloadKind{RELOAD_MODS}},
		{"failed mods", RELOAD_MODS, true, false, []ReloadKind{RELOAD_MODS}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := &logBuf{}
			g := NewGame(nil, slog.New(slog.NewTextHandler(log, nil)))
			hooks := &stateHooks{
				recScripts: &recScripts{},
				reloadOK:   map[ReloadKind]bool{RELOAD_MODS: !tt.modsFail},
			}
			g.Scripts = hooks

			if tt.kind == RELOAD_ALL {
				g.ReloadAllNow()
			} else if ok := g.reloadInfo(tt.kind, 0); ok != tt.wantOK {
				t.Errorf("reload returned %t, want %t", ok, tt.wantOK)
			}
			if !slices.Equal(hooks.reloaded, tt.want) {
				t.Errorf("reloaded %v, want %v", hooks.reloaded, tt.want)
			}
			if got := slices.Contains(log.lines(), "[Error - Game::reloadInfo] Failed to reload mods."); got != tt.modsFail {
				t.Errorf("logged mods failure: %t, want %t", got, tt.modsFail)
			}
		})
	}
}

func TestReloadAllUsesRegularPartsResult(t *testing.T) {
	wantParts := []ReloadKind{
		RELOAD_ACTIONS, RELOAD_CHAT, RELOAD_CONFIG, RELOAD_CREATUREEVENTS,
		RELOAD_GLOBALEVENTS, RELOAD_HIGHSCORES, RELOAD_ITEMS, RELOAD_MONSTERS, RELOAD_MOVEEVENTS, RELOAD_NPCS,
		RELOAD_OUTFITS, RELOAD_QUESTS, RELOAD_RAIDS, RELOAD_SPELLS, RELOAD_STAGES,
		RELOAD_TALKACTIONS, RELOAD_VOCATIONS, RELOAD_WEAPONS, RELOAD_MODS,
	}
	tests := []struct {
		name       string
		failedPart ReloadKind
		modsFail   bool
		wantOK     bool
	}{
		{"all succeed", 0, false, true},
		{"mods fail", 0, true, true},
		{"regular part fails", RELOAD_CONFIG, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := &logBuf{}
			g := NewGame(nil, slog.New(slog.NewTextHandler(log, nil)))
			g.Scripts = &stateHooks{reloadOK: map[ReloadKind]bool{RELOAD_MODS: !tt.modsFail}}
			var called []ReloadKind
			ok := reloadAllParts(func(part ReloadKind) bool {
				called = append(called, part)
				if part == RELOAD_MODS {
					return g.reloadPart(part)
				}
				return part != tt.failedPart
			})
			if ok != tt.wantOK {
				t.Errorf("full reload returned %t, want %t", ok, tt.wantOK)
			}
			if !slices.Equal(called, wantParts) {
				t.Errorf("reloaded %v, want %v", called, wantParts)
			}
			if got := slices.Contains(log.lines(), "[Error - Game::reloadInfo] Failed to reload mods."); got != tt.modsFail {
				t.Errorf("logged mods failure: %t, want %t", got, tt.modsFail)
			}
		})
	}
}

func TestActionReloadFailureReachesOperator(t *testing.T) {
	log := &logBuf{}
	g := NewGame(nil, slog.New(slog.NewTextHandler(log, nil)))
	g.Scripts = &stateHooks{reloadOK: map[ReloadKind]bool{RELOAD_ACTIONS: false}}
	client := &recClient{}
	player := g.newPlayer("Alice", client)
	player.setID()
	g.creatures[player.ID()] = &player.Creature

	if g.reloadInfo(RELOAD_ACTIONS, player.ID()) {
		t.Error("reloadInfo reported success after the action reload failed")
	}
	want := fmt.Sprintf("text:%#x:Failed to reload.", int32(enums.MSG_STATUS_CONSOLE_BLUE))
	if got := client.events(); !slices.Equal(got, []string{want}) {
		t.Errorf("operator received %v, want %q", got, want)
	}
	if !slices.Contains(log.lines(), "[Error - Game::reloadInfo] Failed to reload actions.") {
		t.Error("action reload failure was not logged")
	}
}
