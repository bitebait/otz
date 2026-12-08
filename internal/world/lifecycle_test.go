// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/tools"
)

// Shutdown clears spawn and raid state and timers while placed creatures remain in the map.
func TestReleaseSpawnsAndRaids(t *testing.T) {
	var catalog *datapack.Monsters
	catalog, warnings, ok := catalog.LoadMonster(filepath.Join(dataRoot, "monster", "Rats", "rat.xml"),
		"Rat", realCatalog(t), datapack.MonsterOptions{})
	if !ok {
		t.Fatalf("rat load: %v", warnings)
	}
	dir := t.TempDir()
	raidPos := pos(115, 110, 7)
	if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(fmt.Sprintf(
		`<raid><itemspawn delay="3000" id="2148" x="%d" y="%d" z="%d"/></raid>`, raidPos.X, raidPos.Y, raidPos.Z)), 0o600); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, "raids.xml")
	if err := os.WriteFile(index, []byte(`<raids><raid name="probe" file="probe.xml" interval2="1" margin="0"/></raids>`), 0o600); err != nil {
		t.Fatal(err)
	}
	raids, warns, err := datapack.LoadRaids(index)
	if err != nil || len(warns) != 0 || raids.Len() != 1 {
		t.Fatalf("test raid: %v %v", err, warns)
	}

	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g := e.s.g
		counter := &raidVMCounter{stateHooks: e.h}
		g.Scripts = counter
		doc, err := tools.ParseXML("spawn.xml", []byte(
			`<spawn centerpos="109,106,7" radius="3"><monster name="Rat" x="0" y="0" spawntime="2"/><monster name="Rat" x="1" y="0" spawntime="2"/></spawn>`))
		if err != nil {
			t.Fatal(err)
		}
		spawn, warnings := datapack.ParseSpawnNode(doc.Root, doc.Path)
		if spawn == nil || len(warnings) != 0 {
			t.Fatalf("spawn load: %+v, warnings=%v", spawn, warnings)
		}
		g.Monsters = catalog
		g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{spawn}})
		g.startSpawns()
		g.SetRaids(raids)
		g.SetRaidsIndexLoaded(true)
		if !g.startRaids() {
			t.Fatal("the periodic raid check should start")
		}
		if started, missing := g.ExecuteRaid("probe"); !started || missing {
			t.Fatalf("raid started=%v missing=%v", started, missing)
		}
		var rats []*Creature
		for _, c := range g.creatures {
			if c.monster != nil && c.Name() == "Rat" {
				rats = append(rats, c)
			}
		}
		if len(rats) != 2 {
			t.Fatalf("the spawn should create 2 Rats, created %d", len(rats))
		}
		if !g.RemoveCreature(rats[0]) {
			t.Fatal("rat removal")
		}
		kept := rats[1]
		if kept.IsRemoved() {
			kept, rats[0] = rats[0], rats[1]
		}
		if g.spawnGroups[0].event == 0 {
			t.Fatal("removal should schedule the respawn check")
		}
		if st := g.LifecycleState(); st.SpawnGroups != 1 || st.LinkedMonsters < 1 || !st.SpawnsStarted || !st.SpawnsLoaded ||
			st.Raids != 1 || !st.RaidRunning || !st.RaidTimer || !st.RaidStarted {
			t.Fatalf("status before cleanup: %+v", st)
		}
		at := kept.Position()
		pending := map[string]dispatchEvent{"respawn check": g.spawnGroups[0].event, "periodic raid check": g.raidState.timer,
			"active raid event": g.raidState.running.timer}
		for what, id := range pending {
			if id == 0 {
				t.Fatalf("%s should be scheduled before cleanup", what)
			}
		}

		g.ReleaseSpawnsAndRaids()
		for what, id := range pending {
			if e.vs.StopEvent(id) {
				t.Errorf("%s remains in the scheduler after cleanup", what)
			}
		}
		if st := g.LifecycleState(); st != (LifecycleState{}) {
			t.Errorf("status after cleanup: %+v, expected zero", st)
		}
		if kept.IsRemoved() || kept.Position() != at || kept.monster.spawn != nil {
			t.Errorf("the map rat should stay where it was and without link: removed=%v in %v (was %v) link=%v",
				kept.IsRemoved(), kept.Position(), at, kept.monster.spawn != nil)
		}
		if counter.resets != 0 {
			t.Errorf("shutdown cannot ask for another Raid VM: %d ResetRaidVM", counter.resets)
		}
		before := len(g.creatures)
		e.vs.advance(10 * 60_000)
		if tile := g.Map.TileAt(raidPos); tile != nil {
			for _, it := range tile.DownItems() {
				if it.ID == 2148 {
					t.Error("the raid event fired after cleanup")
				}
			}
		}
		if len(g.creatures) != before || g.raidState.timer != 0 || g.raidState.running != nil {
			t.Errorf("outstanding events fired: %d→%d creatures, raid timer %d", before, len(g.creatures), g.raidState.timer)
		}
		g.ReleaseSpawnsAndRaids()
		if st := g.LifecycleState(); st != (LifecycleState{}) {
			t.Errorf("second cleanup changed state: %+v", st)
		}

		g.SetRaids(raids)
		g.clearRaids()
		if counter.resets != 1 || len(g.raidState.list) != 0 {
			t.Errorf("clearRaids: %d ResetRaidVM calls and %d raids, expected 1 and 0", counter.resets, len(g.raidState.list))
		}
	})
}
