// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func FuzzSpawnsXML(f *testing.F) {
	f.Add(int8(1), uint8(100), false, false)
	f.Add(int8(-2), uint8(1), true, false)
	f.Add(int8(0), uint8(0), false, true)
	f.Fuzz(func(t *testing.T, dx int8, seconds uint8, centerAlias, missingCenter bool) {
		center := `centerx="10" centery="20" centerz="7"`
		if centerAlias {
			center = `centerpos="10,20,7"`
		}
		if missingCenter {
			center = `centerx="10" centerz="7"`
		}
		interval := ""
		if seconds > 0 {
			interval = fmt.Sprintf(` spawntime="%d"`, seconds)
		}
		fragment := fmt.Sprintf(`<spawn %s radius="3"><monster name="rat" x="%d"%s/><npc name="guide" y="2"/></spawn>`, center, dx, interval)
		prior := &Spawns{List: []*Spawn{{Center: position.New(10, 20, 7)}}}
		got, warnings, err := fuzzChannelsXMLLoader("<spawns>"+fragment+"</spawns>").LoadSpawnsWith("spawn.xml", SpawnOptions{Prior: prior})
		node, modWarnings := ParseSpawnNode(fuzzDatapackNode(t, fragment), "spawn.xml")
		if err != nil || !slices.Equal(warnings, modWarnings) || len(prior.List) != 1 || got.List[0] != prior.List[0] {
			t.Fatalf("inconsistent spawn loading: %v, %v, %v", err, warnings, modWarnings)
		}
		if missingCenter {
			if node != nil || len(got.List) != 1 {
				t.Fatal("spawn with incomplete center was accepted")
			}
			return
		}
		if node == nil || len(got.List) != 2 || !reflect.DeepEqual(node, got.List[1]) || node.Center != prior.List[0].Center ||
			len(node.Npcs) != 1 || node.Npcs[0].Pos != position.New(10, 22, 7) {
			t.Fatalf("wrong spawn or NPC offset: %+v", node)
		}
		minimum := uint32(MinSpawnInterval / 1000)
		if seconds > 0 && uint32(seconds) <= minimum {
			if len(node.Monsters) != 0 || len(warnings) != 1 {
				t.Fatal("too short spawn interval was accepted")
			}
		} else if len(node.Monsters) != 1 || node.Monsters[0].Pos != position.New(uint16(10+int(dx)), 20, 7) ||
			node.Monsters[0].IntervalMS != max(minimum, uint32(seconds))*1000 {
			t.Fatalf("wrong monster offset or interval: %v", node.Monsters)
		}
	})
}
