// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestRaidSpawnDiagnostic(t *testing.T) {
	const announcement = "second raid event"
	for _, tc := range []struct {
		name      string
		event     string
		log       string
		allocated uint32
		placed    bool
		continues bool
	}{
		{
			name:  "unknown type",
			event: `<singlespawn delay="100" name="Tipo Inexistente" x="115" y="110" z="7"/>`,
			log:   "[Error - SingleSpawnEvent::executeEvent] Cannot create monster Tipo Inexistente",
		},
		{
			name:      "tile_ausente",
			event:     `<singlespawn delay="100" name="rAt" x="160" y="110" z="7"/>`,
			log:       "[Error - SingleSpawnEvent::executeEvent] Cannot spawn monster rAt",
			allocated: 1,
		},
		{
			name:      "spawn_valido",
			event:     `<singlespawn delay="100" name="rAt" x="115" y="110" z="7"/>`,
			allocated: 1, placed: true, continues: true,
		},
		{
			name:      "area spawn without a tile",
			event:     `<areaspawn delay="100" radius="0" centerx="160" centery="110" centerz="7"><monster name="Rat" amount="1"/></areaspawn>`,
			allocated: 1, continues: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			index := filepath.Join(dir, "raids.xml")
			if err := os.WriteFile(index, []byte(`<raids><raid name="probe" file="probe.xml" interval2="1" margin="0" reftype="single" ref="true"/></raids>`), 0o600); err != nil {
				t.Fatal(err)
			}
			xml := `<raid>` + tc.event + `<announce delay="200" type="event" message="` + announcement + `"/></raid>`
			if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(xml), 0o600); err != nil {
				t.Fatal(err)
			}
			raids, warnings, err := datapack.LoadRaids(index)
			if err != nil || len(warnings) != 0 || raids.Len() != 1 {
				t.Fatalf("raid load: %v, %v", err, warnings)
			}
			e := stateScenario(t, "", time.Unix(10, 0))
			var monsters *datapack.Monsters
			monsters, warnings, ok := monsters.LoadMonster(filepath.Join(dataRoot, "monster", "Rats", "rat.xml"), "Rat", e.s.g.Items, datapack.MonsterOptions{})
			if !ok || monsters.Get("Rat") == nil || monsters.Get("Tipo Inexistente") != nil {
				t.Fatalf("Test catalog: %v", warnings)
			}

			e.s.must(func() {
				g := e.s.g
				g.Monsters = monsters
				g.SetRaids(raids)
				if started, missing := g.ExecuteRaid("probe"); !started || missing {
					t.Errorf("start of the raid: started=%v, missing=%v", started, missing)
					return
				}
				run := g.raidState.running
				ids, creatures, count := len(g.usedAutoIDs), len(g.creatures), g.monsterCount
				lastID := g.nextAutoID
				mark := len(e.logs.lines())
				e.vs.advance(100)

				var wantLog []string
				if tc.log != "" {
					wantLog = []string{tc.log}
				}
				if got := e.logs.lines()[mark:]; !slices.Equal(got, wantLog) {
					t.Errorf("diagnosis=%q, expected %q", got, wantLog)
				}
				if allocated := g.nextAutoID - lastID; allocated != tc.allocated {
					t.Errorf("autoIDs allocated=%d, expected %d", allocated, tc.allocated)
				}
				var refs uint32
				if tc.placed {
					ids++
					creatures++
					count++
					refs++
					onTile := g.Map.TileAt(pos(115, 110, 7)).Creatures()
					if len(onTile) != 1 || onTile[0].Name() != "Rat" || g.CreatureByID(onTile[0].id) != onTile[0] || onTile[0].monster.raid != run {
						t.Error("Rat must be in the tile, in the creature register and linked to the raid")
					}
				}
				if len(g.usedAutoIDs) != ids || len(g.creatures) != creatures || g.monsterCount != count || run.refs != refs {
					t.Errorf("status after spawn: %d autoIDs in use, %d creatures, %d monsters, %d references",
						len(g.usedAutoIDs), len(g.creatures), g.monsterCount, run.refs)
				}

				if tc.continues {
					if g.raidState.running != run || run.timer == 0 || run.index != 2 {
						t.Error("the second event should be scheduled")
					}
				} else if g.raidState.running != nil || run.timer != 0 || run.index != 0 {
					t.Error("the failure should end the raid and cancel its upcoming events")
				}
				e.vs.advance(100)
				if got := e.cl["Alice"].has(announcement); got != tc.continues {
					t.Errorf("execution of the second event=%v, expected %v", got, tc.continues)
				}
			})
		})
	}
}

func TestRaidItemReference(t *testing.T) {
	for _, mode := range []string{"block", "single"} {
		for _, tc := range []struct {
			name string
			seed uint16
		}{
			{name: "absorbed into existing stack", seed: 70},
			{name: "remainder recreated", seed: 90},
			{name: "item published"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				index := filepath.Join(dir, "raids.xml")
				list := fmt.Sprintf(`<raids><raid name="Probe" file="probe.xml" interval2="1" margin="0" reftype="%s" ref="yes"/></raids>`, mode)
				if err := os.WriteFile(index, []byte(list), 0o600); err != nil {
					t.Fatal(err)
				}
				body := `<raid><itemspawn delay="100" id="2148" subType="20" x="115" y="110" z="7"/></raid>`
				if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				raids, warnings, err := datapack.LoadRaids(index)
				if err != nil || len(warnings) != 0 || raids.Len() != 1 {
					t.Fatalf("raid load: %v, %v", err, warnings)
				}

				e := stateScenario(t, "", time.Unix(10, 0))
				e.s.must(func() {
					const (
						itemID   = 2148
						duration = 12345
						eventEnd = 10100
					)
					g := e.s.g
					g.SetRaids(raids)
					defer g.releaseRaids()
					tile := g.Map.TileAt(pos(115, 110, 7))
					var pile *Item
					if tc.seed != 0 {
						pile = g.CreateItem(itemID, tc.seed)
						if pile == nil {
							t.Error("fixture must create the stack")
							return
						}
						pile.SetDuration(duration)
						var remainder uint32
						var stack *Item
						if g.internalAddItem(cyl{t: tile}, pile, indexWhereever, FLAG_NOLIMIT, &remainder, &stack) != enums.RET_NOERROR || pile.Tile() != tile {
							t.Error("fixture should publish the stack in the tile")
							return
						}
					}
					if started, missing := g.ExecuteRaid("Probe"); !started || missing || g.raidState.running == nil {
						t.Error("the raid should schedule the itemsspawn")
						return
					}
					run := g.raidState.running
					e.vs.advance(100)
					items := tile.DownItems()
					wantObjects := 1
					if tc.seed+20 > 100 {
						wantObjects = 2
					}
					if len(items) != wantObjects {
						t.Errorf("Tile with %d batteries, expected %d", len(items), wantObjects)
						return
					}

					if tc.seed == 0 {
						pile = items[0]
						if pile.raidRun() != run || run.refs != 1 {
							t.Errorf("the published item should support a reference, counter=%d", run.refs)
						}
					} else {
						if pile.raidRun() != nil || run.refs != 0 || pile.Duration() != duration {
							t.Errorf("pre-existing stack: link=%t counter=%d duration=%d", pile.raidRun() != nil, run.refs, pile.Duration())
						}
						for _, item := range items {
							if item != pile && (item.ID != itemID || item.ItemCount() != 10 || item.raidRun() != nil) {
								t.Error("the recreated leftover must be an unlinked stack of 10")
							}
						}
					}
					count := min(tc.seed+20, 100)
					if pile.Tile() != tile || pile.ItemCount() != count {
						t.Errorf("the stack must be on the tile with %d units, got %d", count, pile.ItemCount())
					}

					wantEnd := uint64(eventEnd)
					blocked := tc.seed == 0 && mode == "block"
					wantIndex := 0
					if tc.seed == 0 {
						wantIndex = 1
					}
					if blocked {
						wantEnd = 0
					}
					e.vs.advance(60_000)
					if got := g.raidState.running; (blocked && got != run) || (!blocked && got != nil) ||
						run.timer != 0 || run.index != wantIndex || g.raidState.lastEnd != wantEnd {
						t.Errorf("After the event: on-going raid=%t timer=%d position=%d end=%d", got != nil, run.timer, run.index, g.raidState.lastEnd)
					}
					if tc.seed == 0 {
						wantStarted := !blocked
						if started, missing := g.ExecuteRaid("Probe"); started != wantStarted || missing || run.timer != 0 {
							t.Errorf("still referenced attempt: return=%t missing=%t timer=%d", started, missing, run.timer)
						}
					}

					if g.internalRemoveItem(pile, 1) != enums.RET_NOERROR || pile.IsRemoved() || pile.ItemCount() != count-1 {
						t.Error("Remove a unit must preserve the stack")
					}
					if blocked {
						wantEnd = uint64(eventEnd + 60_000)
					}
					if pile.raidRun() != nil || run.refs != 0 || run.index != 0 || g.raidState.running != nil || g.raidState.lastEnd != wantEnd {
						t.Errorf("After removing a unit: link=%t refs=%d position=%d in progress=%t end=%d", pile.raidRun() != nil, run.refs, run.index, g.raidState.running != nil, g.raidState.lastEnd)
					}
					if started, missing := g.ExecuteRaid("Probe"); !started || missing || run.timer == 0 || g.raidState.running != run {
						t.Error("the raid should schedule a new run with the stack still in the tile")
					}
				})
			})
		}
	}
}

func TestRaidStartupBeforeQuests(t *testing.T) {
	start := time.UnixMilli(2_000)
	e := stateScenario(t, "updatePremiumStateAtStartup = false\n", start)
	e.s.must(func() {
		g := e.s.g
		g.Spawns = &datapack.Spawns{}
		g.Scripts = storageOrderHooks{e.h, &e.order}
		g.AfterNPCStartup = func() {
			if !g.spawnsStarted || g.raidState.started {
				t.Error("the raids should be loaded between the start-up of the spawns and the raids.")
			}
			g.SetRaids(&datapack.Raids{})
			g.SetRaidsIndexLoaded(true)
			e.order = append(e.order, "load raids")
		}
		g.AfterRaidStartup = func() {
			if !g.raidState.started || g.raidState.lastEnd != uint64(start.UnixMilli()) {
				t.Errorf("raid startup before the quests: started=%t lastEnd=%d", g.raidState.started, g.raidState.lastEnd)
			}
			e.order = append(e.order, "load quests")
			e.vs.now += 15_000
		}
		g.SetGameStateNow(GAMESTATE_INIT)
		e.wantOrder(t, "INIT", "state:2", "load raids", "load quests", "load storage", "init:loadGameState", "startup hook", "init:startup", "init:temporials")
		for _, event := range e.vs.evs {
			if event.id == g.raidState.timer && event.due == start.UnixMilli()+60_000 {
				return
			}
		}
		t.Error("the first check needs to be scheduled 60 s after the raids startup")
	})
}

func TestModRaidRunsManuallyWithInvalidIndex(t *testing.T) {
	dir := t.TempDir()
	const message = "Raid do mod disparou"
	modRaidsDir := filepath.Join(dir, "mods", "raids")
	if err := os.MkdirAll(modRaidsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `<raid><announce delay="100" type="event" message="` + message + `"/></raid>`
	if err := os.WriteFile(filepath.Join(modRaidsDir, "mod.xml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := tools.ParseXML("mod.xml", []byte(`<raid name="Mod Raid" file="mod.xml" interval2="1" margin="0"/>`))
	if err != nil {
		t.Fatal(err)
	}
	mod, warnings := datapack.ParseRaidNode(doc.Root, filepath.Join(dir, "mods"), dir, datapack.RaidOptions{})
	if mod == nil || len(warnings) != 0 {
		t.Fatalf("load mod: %v, %v", mod, warnings)
	}
	var prior *datapack.Raids
	prior, _ = prior.WithRaid(mod, false)
	index := filepath.Join(dir, "raids.xml")
	if err := os.WriteFile(index, []byte(`<raids><raid`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, _, indexErr := datapack.LoadRaidsWith(index, datapack.RaidOptions{Prior: prior})
	if loaded != nil || indexErr == nil {
		t.Fatalf("Invalid index: catalog=%v, error=%v", loaded, indexErr)
	}

	e := stateScenario(t, "", time.UnixMilli(2_000))
	e.s.must(func() {
		g := e.s.g
		g.AfterNPCStartup = func() {
			g.SetRaids(prior)
			g.SetRaidsIndexLoaded(indexErr == nil)
		}
		g.SetGameStateNow(GAMESTATE_INIT)
		if g.raidState.started || g.raidState.timer != 0 || g.raidState.lastEnd != 0 {
			t.Fatal("Invalid index started periodic verification")
		}
		if started, missing := g.ExecuteRaid("mod raid"); !started || missing {
			t.Fatalf("Manual execution of loaded raid: started=%t missing=%t", started, missing)
		}
		e.vs.advance(100)
		if !e.cl["Alice"].has(message) || g.raidState.timer != 0 {
			t.Fatal("the manual raid should announce without scheduling periodic check")
		}
	})
}

func TestRaidReferencesAcrossReload(t *testing.T) {
	s := newScenario(t, "")
	dir := t.TempDir()
	index := filepath.Join(dir, "raids.xml")
	body := filepath.Join(dir, "war.xml")
	if err := os.WriteFile(index, []byte(`<raids><raid name="War" file="war.xml" interval2="20" margin="0" reftype="block" ref="true"/></raids>`), 0600); err != nil {
		t.Fatal(err)
	}
	xml := `<raid><itemspawn id="2148" subType="100" x="105" y="105" z="7" delay="100"/></raid>`
	if err := os.WriteFile(body, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, warnings, err := datapack.LoadRaids(index)
	if err != nil || len(warnings) != 0 || catalog.Len() != 1 {
		t.Fatalf("load: %v, %v", err, warnings)
	}
	s.must(func() {
		g := s.g
		g.MonsterRandom = func(lo, _ int32) int32 { return lo }
		tile := g.Map.TileAt(pos(105, 105, 7))
		run := func() (*raidRun, *Item) {
			g.SetRaids(catalog)
			if started, missing := g.ExecuteRaid("war"); !started || missing {
				t.Error("raid not initiated")
				return nil, nil
			}
			r := g.raidState.running
			if !g.executeRaidEvent(r, r.events[0]) {
				t.Error("itemsspawn failed")
				return nil, nil
			}
			g.resetRaid(r)
			for _, it := range tile.DownItems() {
				if it.raidRun() == r {
					return r, it
				}
			}
			return r, nil
		}
		oldRun, oldItem := run()
		if oldItem == nil || oldRun.refs != 1 || g.raidState.running != oldRun {
			t.Fatal("BLOCK released with live item")
		}
		g.clearRaids()
		nextRun, nextItem := run()
		if nextItem == nil || nextRun == oldRun || nextRun.refs != 1 || g.raidState.running != nextRun {
			t.Fatal("current generation reference not installed")
		}
		if g.internalRemoveItem(oldItem, -1) != enums.RET_NOERROR || nextRun.refs != 1 || g.raidState.running != nextRun {
			t.Errorf("removal of the previous generation changed the current raid")
		}
		if g.internalRemoveItem(nextItem, 1) != enums.RET_NOERROR || nextItem.IsRemoved() || nextRun.refs != 0 || g.raidState.running != nil {
			t.Errorf("partial removal did not close the raid: removed=%v refs=%d", nextItem.IsRemoved(), nextRun.refs)
		}
	})
}

func TestRaidItemDisposal(t *testing.T) {
	const gold, sword = 2148, 2376
	for _, tc := range []struct {
		name         string
		id           uint16
		seed         uint16
		playerLogout bool
	}{
		{name: "stack-replaced", id: gold},
		{name: "stack-merged", id: gold, seed: 80},
		{name: "container-removed", id: sword},
		{name: "player-logout", id: sword, playerLogout: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			index := filepath.Join(dir, "raids.xml")
			if err := os.WriteFile(index, []byte(`<raids><raid name="Probe" file="probe.xml" interval2="1" margin="0" reftype="block" ref="yes"/></raids>`), 0600); err != nil {
				t.Fatal(err)
			}
			amount := 1
			if tc.id == gold {
				amount = 20
			}
			body := fmt.Sprintf(`<raid><itemspawn delay="100" id="%d" subType="%d" x="115" y="110" z="7"/></raid>`, tc.id, amount)
			if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			raids, _, err := datapack.LoadRaids(index)
			if err != nil || raids.Len() != 1 {
				t.Fatalf("raid load: %v", err)
			}
			e := stateScenario(t, "", time.Unix(10, 0))
			s := e.s
			s.must(func() {
				g := s.g
				g.SetRaids(raids)
				defer g.releaseRaids()
				if started, _ := g.ExecuteRaid("Probe"); !started {
					t.Error("test raid did not start")
					return
				}
				e.vs.advance(100)
				run := g.raidState.running
				from := g.Map.TileAt(pos(115, 110, 7))
				if run == nil || run.refs != 1 || run.timer != 0 || len(from.DownItems()) != 1 {
					t.Error("the raid must wait for the only instance created")
					return
				}
				it := from.DownItems()[0]
				at := pos(116, 110, 7)
				to := g.Map.TileAt(at)
				if tc.id == gold {
					if tc.seed != 0 {
						to.InternalAddItem(mustItem(t, g, gold, tc.seed))
					}
					if rv, _ := g.internalMoveItem(nil, cyl{t: from}, cyl{t: to}, it, indexWhereever, uint32(amount), 0); rv != enums.RET_NOERROR {
						t.Errorf("Stack transfer: %v", rv)
					}
					if got := to.DownItems(); len(got) != 1 || got[0].ItemCount() != tc.seed+uint16(amount) || !it.IsRemoved() {
						t.Error("transfer must preserve the count and retire the source instance")
					}
				} else {
					bag := mustItem(t, g, 1988, 1)
					if tc.playerLogout {
						if !g.addThing(nil, cyl{p: s.pl("Alice")}, int32(SLOT_BACKPACK), bag) {
							t.Error("player without test backpack")
							return
						}
					} else {
						to.InternalAddItem(bag)
					}
					if rv, moved := g.internalMoveItem(nil, cyl{t: from}, cyl{c: bag}, it, indexWhereever, 1, 0); rv != enums.RET_NOERROR || moved != it || it.raidRun() != run {
						t.Error("moving the same item to the container should save the reference")
						return
					}
					if tc.playerLogout {
						player := s.pl("Alice")
						g.PlayerLogout(player.id)
						if g.PlayerByName("Alice") != nil {
							t.Error("logout not finished")
						}
						if it.raidRun() != run || run.refs != 1 {
							t.Error("open session must keep the instance until disconnect")
						}
						player.ReleaseClient(e.cl["Alice"])
					} else if ret := g.internalRemoveItem(bag, -1); ret != enums.RET_NOERROR {
						t.Errorf("container removal: %v", ret)
					}
					g.cleanup()
				}
				if it.raidRun() != nil || run.refs != 0 || g.raidState.running != nil {
					t.Error("discarded instance still blocks the raids scheduler")
				}
				if started, _ := g.ExecuteRaid("Probe"); !started {
					t.Error("scheduler refused to execute after discarding last item")
				}
			})
		})
	}
}

// Raid references on items outlive the finished run without retaining its definition.
func TestRetiredRaidReleasesDefinitionButKeepsItems(t *testing.T) {
	dir := t.TempDir()
	raidPos := pos(115, 110, 7)
	if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(fmt.Sprintf(
		`<raid><itemspawn delay="100" id="2148" x="%d" y="%d" z="%d" ref="yes"/></raid>`, raidPos.X, raidPos.Y, raidPos.Z)), 0o600); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, "raids.xml")
	if err := os.WriteFile(index, []byte(`<raids><raid name="probe" file="probe.xml" interval2="1" margin="0" reftype="block"/></raids>`), 0o600); err != nil {
		t.Fatal(err)
	}
	raids, warns, err := datapack.LoadRaids(index)
	if err != nil || len(warns) != 0 || raids.Len() != 1 {
		t.Fatalf("test raid: %v %v", err, warns)
	}
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g := e.s.g
		g.SetRaids(raids)
		g.SetRaidsIndexLoaded(true)
		if started, missing := g.ExecuteRaid("probe"); !started || missing {
			t.Fatalf("raid started=%v missing=%v", started, missing)
		}
		e.vs.advance(200)
		var item *Item
		for _, it := range g.Map.TileAt(raidPos).DownItems() {
			if it.ID == 2148 {
				item = it
			}
		}
		if item == nil {
			t.Fatal("the raid should have created the item")
		}
		run := item.raidRun()
		if link := item.RaidLink(); !link.Linked || !link.HoldsDefinition || link.Events != 1 || run == nil || run.refs != 1 {
			t.Fatalf("before cleaning the item points to the raid and definition: %+v", link)
		}

		g.ReleaseSpawnsAndRaids()
		if link := item.RaidLink(); !link.Linked || link.HoldsDefinition || link.Events != 0 {
			t.Errorf("after cleaning the item does not hold the definition or events: %+v", link)
		}
		if item.IsRemoved() || item.Tile() != g.Map.TileAt(raidPos) {
			t.Error("the raid item continues on the map")
		}
		g.resetRaid(run)
		if rv := g.internalRemoveItem(item, -1); rv != enums.RET_NOERROR || run.refs != 1 {
			t.Errorf("remove closed raid item: rv=%d refs=%d (run count closed does not change)", rv, run.refs)
		}
	})
}

type raidBufferProbe struct {
	GameScripts
	catalog *datapack.Raids
	raid    *datapack.Raid
	indexes []int
	sources []string
}

func (p *raidBufferProbe) RetainRaidBuffers(catalog *datapack.Raids) { p.catalog = catalog }

func (p *raidBufferProbe) RunRegisteredRaidBuffer(raid *datapack.Raid, index int, source string) bool {
	p.raid = raid
	p.indexes = append(p.indexes, index)
	p.sources = append(p.sources, source)
	return true
}

func TestScheduledRaidBuffersUseCatalogIdentity(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "raids.xml")
	if err := os.WriteFile(index, []byte(`<raids><raid name="probe" file="probe.xml" interval2="1" margin="0"/></raids>`), 0o600); err != nil {
		t.Fatal(err)
	}
	source := `<raid><script delay="125"><![CDATA[_result = true]]></script><script delay="250"><![CDATA[_result = true]]></script></raid>`
	if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, warnings, err := datapack.LoadRaidsWith(index, datapack.RaidOptions{
		ConfigureScript: func(s datapack.RaidScriptSource) (bool, []datapack.Warning) { return s.Buffer != "", nil },
	})
	if err != nil || len(warnings) != 0 || catalog.Len() != 1 {
		t.Fatalf("raid load error %v, warnings %v", err, warnings)
	}
	e := stateScenario(t, "", time.UnixMilli(2000))
	hooks := &raidBufferProbe{}
	e.s.must(func() {
		g := e.s.g
		hooks.GameScripts = g.Scripts
		g.Scripts = hooks
		g.SetRaids(catalog)
		if started, missing := g.ExecuteRaid("probe"); !started || missing || hooks.catalog != catalog {
			t.Fatalf("catalog=%p, started=%t, missing=%t", hooks.catalog, started, missing)
		}
		e.vs.advance(125)
		e.vs.advance(125)
		if hooks.raid != catalog.At(0) || !slices.Equal(hooks.indexes, []int{0, 1}) ||
			!slices.Equal(hooks.sources, []string{"_result = true", "_result = true"}) {
			t.Fatalf("dispatch recorded indexes %v and sources %v", hooks.indexes, hooks.sources)
		}
		g.SetRaids(nil)
		if hooks.catalog != nil {
			t.Fatal("removed catalog was not published")
		}
		g.Scripts = hooks.GameScripts
	})
}
