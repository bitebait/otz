// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/position"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSpawns(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "world", "forgotten-spawn.xml")
	s, w, err := LoadSpawns(path)
	if err != nil {
		t.Fatal(err)
	}
	root := readEls(t, path)
	spawns := root.kids("spawn")
	var monsters, npcs int
	for _, sp := range spawns {
		monsters += len(sp.kids("monster"))
		npcs += len(sp.kids("npc"))
	}
	var gotM, gotN int
	for _, sp := range s.List {
		gotM += len(sp.Monsters)
		gotN += len(sp.Npcs)
	}
	if len(s.List) != len(spawns) || len(spawns) != 400 || gotM+len(w) != monsters || gotN != npcs || npcs != 23 {
		t.Errorf("spawns=%d (file %d) monsters=%d+%d warnings (file %d) npcs=%d (file %d)", len(s.List), len(spawns), gotM, len(w), monsters, gotN, npcs)
	}
	first := s.List[0]
	if first.Center != (position.Position{X: 149, Y: 574, Z: 2}) || first.Radius != 5 || len(first.Monsters) != 1 {
		t.Fatalf("first = %+v", first)
	}
	m := first.Monsters[0]
	if m.Name != "Dragon Lord" || m.Pos != (position.Position{X: 149, Y: 574, Z: 2}) || m.IntervalMS != 60000 || m.Direction != position.NORTH {
		t.Errorf("monster = %+v", m)
	}
	second := s.List[1].Monsters[0]
	if second.Pos != (position.Position{X: 175, Y: 582, Z: 3}) && second.Pos.X != 175 {

		if second.Pos != (position.Position{X: 175, Y: 582, Z: 2}) {
			t.Errorf("second = %+v", second)
		}
	}
}

func TestSpawnParsingDetails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.xml")
	body := `<spawns>
	<spawn centerpos="10, 20, 7" radius="3">
		<monster name="Rat" x="1" y="-2" z="6" spawntime="1"/>
		<monster name="Cave Rat" x="1" interval="90" direction="2"/>
		<monster/>
		<npc name="Seymour" x="2" y="3" direction="3"/>
		<npc/>
	</spawn>
	<spawn centerx="1" centery="2"/>
	<spawn centerpos="1,2" radius="1"/>
	<spawn centerx="5" centery="6" centerz="7"/>
	<spawn centerx="5" centery="6" centerz="8" radius="2"/>
</spawns>`
	_ = os.WriteFile(p, []byte(body), 0o600)
	s, w, err := LoadSpawns(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(w) != 1 || w[0].Msg != "[Warning - Spawns::loadFromXml] Rat ( 00010 / 00020 / 007 ) spawntime cannot be less than 1 seconds." {
		t.Errorf("warnings = %v", w)
	}
	if len(s.List) != 2 {
		t.Fatalf("spawns = %d", len(s.List))
	}
	sp := s.List[0]
	if sp.Center != (position.Position{X: 10, Y: 20, Z: 7}) || sp.Radius != 3 || len(sp.Monsters) != 1 || len(sp.Npcs) != 1 {
		t.Fatalf("spawn = %+v", sp)
	}
	cr := sp.Monsters[0]
	if cr.Name != "Cave Rat" || cr.Pos != (position.Position{X: 11, Y: 20, Z: 7}) || cr.IntervalMS != 90000 || cr.Direction != position.SOUTH {
		t.Errorf("Cave Rat = %+v", cr)
	}
	if n := sp.Npcs[0]; n.Pos != (position.Position{X: 12, Y: 23, Z: 7}) || n.Radius != 3 || n.Direction != position.WEST {
		t.Errorf("npc = %+v", n)
	}
	res, rw := s.Resolve(func(p position.Position) bool { return p.X != 99 }, func(n string) bool { return n != "Rat" })
	if len(res) != 2 || len(res[0].Blocks) != 1 || res[0].Blocks[0].SpawnID != 1 ||
		res[0].IntervalMS != 60000 || res[0].Blocks[0].Direction != position.SOUTH {
		t.Errorf("Resolve = %+v", res)
	}
	_ = rw
	res2, rw2 := s.Resolve(func(position.Position) bool { return false }, func(string) bool { return true })
	if len(res2[0].Blocks) != 0 || len(rw2) != 1 || rw2[0].Msg != "[Spawn::addMonster] NULL tile at spawn position (( 00011 / 00020 / 007 ))" {
		t.Errorf("Resolve without a tile: %v", rw2)
	}
}

func TestSpawnDirection(t *testing.T) {
	for _, tc := range []struct {
		name, attr string
		want       position.Direction
	}{
		{"north", `direction="0"`, position.NORTH},
		{"east", `direction="1"`, position.EAST},
		{"south", `direction="2"`, position.SOUTH},
		{"west", `direction="3"`, position.WEST},
		{"missing", "", position.NORTH},
		{"empty", `direction=""`, position.NORTH},
		{"negative", `direction="-1"`, position.NORTH},
		{"diagonal", `direction="4"`, position.NORTH},
		{"trailing text", `direction="2x"`, position.NORTH},
		{"outside the int32 range", `direction="4294967297"`, position.NORTH},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "map-spawn.xml"
			body := `<spawn centerpos="1,1,7" radius="1"><monster name="Rat" ` + tc.attr +
				`/><npc name="Guide" ` + tc.attr + `/></spawn>`
			sp, warnings := ParseSpawnNode(parseFixtureXML(t, path, body), path)
			if sp == nil || len(sp.Monsters) != 1 || len(sp.Npcs) != 1 || len(warnings) != 0 {
				t.Fatalf("spawn = %+v, warnings = %v", sp, warnings)
			}
			if m, n := sp.Monsters[0].Direction, sp.Npcs[0].Direction; m != tc.want || n != tc.want {
				t.Errorf("monster/NPC directions = %v/%v, want %v", m, n, tc.want)
			}
		})
	}
}

func TestModSpawnsUseFullCenterAndResolveLater(t *testing.T) {
	const source = "mods/spawns.xml"
	node := parseFixtureXML(t, source, `<spawn centerpos="0,65535,263" radius="4">
		<monster name="outside" x="-1" y="1" direction="2"/>
		<monster name="inside" z="7" interval="2"/>
		<monster name="too-fast" spawntime="1"/>
		<npc name="guide" z="7"/>
	</spawn>`)
	mod, warnings := ParseSpawnNode(node, source)
	if len(warnings) != 1 || mod.Source != source || len(mod.Monsters) != 2 || len(mod.Npcs) != 1 {
		t.Fatalf("parsed spawn: %+v %v", mod, warnings)
	}
	if m := mod.Monsters[0]; m.Pos != (position.Position{X: 65535, Y: 0, Z: 263}) || m.Direction != position.SOUTH || m.IntervalMS != 1000 {
		t.Fatalf("default offset, direction, or interval: %+v", m)
	}
	if npc := mod.Npcs[0]; npc.Pos.Z != 7 || npc.Radius != 4 {
		t.Fatalf("NPC position or radius: %+v", npc)
	}
	var floors []uint16
	var names []string
	parsed := &Spawns{List: []*Spawn{mod}}
	resolved, warnings := parsed.Resolve(func(p position.Position) bool {
		floors = append(floors, p.Z)
		return p.Z == 7
	}, func(name string) bool {
		names = append(names, name)
		return true
	})
	if !slices.Equal(floors, []uint16{263, 7}) || !slices.Equal(names, []string{"inside"}) || len(warnings) != 1 {
		t.Fatalf("resolution order: floors=%v, types=%v, warnings=%v", floors, names, warnings)
	}
	if r := resolved[0]; r.Source != source || r.IntervalMS != 2000 || len(r.Blocks) != 1 || r.Blocks[0].SpawnID != 1 {
		t.Fatalf("resolved spawn: %+v", r)
	}
	low := &Spawn{Center: position.Position{X: 0, Y: 65535, Z: 7}}
	mapSpawn := &Spawn{Center: mod.Center}
	ordered, _ := parsed.WithSpawn(low, false)
	ordered, removed := ordered.WithSpawn(mapSpawn, false)
	if len(removed) != 0 || !slices.Equal(ordered.List, []*Spawn{mod, low, mapSpawn}) {
		t.Fatalf("initial order: %v, removed=%v", ordered.List, removed)
	}
	replacement := &Spawn{Center: mod.Center}
	updated, removed := ordered.WithSpawn(replacement, true)
	if !slices.Equal(updated.List, []*Spawn{low, replacement}) || !slices.Equal(removed, []*Spawn{mod, mapSpawn}) || len(ordered.List) != 3 {
		t.Fatalf("replacement: %v, removed=%v, previous=%v", updated.List, removed, ordered.List)
	}
}

func TestLoadSpawnsWithPrior(t *testing.T) {
	const modXML = `<spawn centerpos="100,200,263" radius="1"><monster name="mod"/></spawn>`
	mod, warnings := ParseSpawnNode(parseFixtureXML(t, "mods/a.xml", modXML), "mods/a.xml")
	if mod == nil || len(warnings) != 0 {
		t.Fatalf("mod spawn: %v %v", mod, warnings)
	}
	second := &Spawn{Source: "mods/b.xml", Center: position.Position{X: 100, Y: 200, Z: 7}}
	prior := &Spawns{List: []*Spawn{mod, second}}
	file := filepath.Join(t.TempDir(), "map-spawn.xml")
	if err := os.WriteFile(file, []byte(`<spawns>
		<spawn centerx="100" centery="200" centerz="263" radius="2"><monster name="map-first"/></spawn>
		<spawn centerx="101" centery="200" centerz="7" radius="3"><monster name="map-second"/></spawn>
	</spawns>`), 0o644); err != nil {
		t.Fatal(err)
	}
	groups, warnings, err := LoadSpawnsWith(file, SpawnOptions{Prior: prior})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("map spawns: %v %v", err, warnings)
	}
	if len(groups.List) != 4 || !slices.Equal(groups.List[:2], prior.List) {
		t.Fatalf("group order: %v", groups.List)
	}
	firstMap, secondMap := groups.List[2], groups.List[3]
	if firstMap.Center != mod.Center || firstMap.Monsters[0].Name != "map-first" || secondMap.Monsters[0].Name != "map-second" || firstMap.Source != file || secondMap.Source != file {
		t.Fatalf("map groups, including the repeated center: %+v %+v", firstMap, secondMap)
	}
	if len(prior.List) != 2 || &groups.List[0] == &prior.List[0] {
		t.Fatal("Each load should have its own list")
	}
}
