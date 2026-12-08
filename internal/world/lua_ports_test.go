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

func TestStepOutClosesDoor(t *testing.T) {
	t.Run("empty", func(t *testing.T) { checkDoorStepOutNotificationOrder(t, false) })
	t.Run("ocupado", func(t *testing.T) { checkDoorStepOutNotificationOrder(t, true) })
}

func TestLuaScriptHostBehavior(t *testing.T) {
	t.Run("world", func(t *testing.T) {
		s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
		def := loadCommerceNPC(t)
		s.must(func() {
			g := s.g
			g.lightLevel = 72
			if light := g.WorldLight(); light != (enums.LightInfo{Level: 72, Color: 0xD7}) {
				t.Errorf("light: %+v", light)
			}
			npc := npcAt(t, g, def, pos(110, 106, 7))
			mob := monsterOf(t, g, pos(110, 107, 7))
			pet := monsterOf(t, g, pos(110, 108, 7))
			pet.setMaster(mob)
			checkCounts := func(want [4]uint32) {
				for kind, n := range want {
					if got := g.WorldCreatureCount(uint32(kind)); got != n {
						t.Errorf("%d selector: %d, expected %d", kind, got, n)
					}
				}
			}
			checkCounts([4]uint32{1, 2, 1, 4})
			var duringRemoval uint32
			s.scripts.onMove = func(_ *Creature, c *Creature, _, _ *Tile, entering bool) uint32 {
				if c == pet && !entering {
					duringRemoval = g.WorldCreatureCount(3)
				}
				return 1
			}
			g.removeCreature(mob, false)
			checkCounts([4]uint32{1, 0, 1, 2})
			if duringRemoval != 3 {
				t.Errorf("count on withdraw invocation: %d, expected 3 (master has already left)", duringRemoval)
			}
			g.removeCreature(&npc.Creature, false)
			checkCounts([4]uint32{1, 0, 0, 1})
			if got := g.WorldCreatureCount(^uint32(0)); got != 0 {
				t.Errorf("invalid selector in World: %d", got)
			}
		})
	})

	t.Run("items", func(t *testing.T) {
		s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
		s.must(func() {
			g := s.g
			from, dest := pos(110, 106, 7), pos(65530, 500, 300)
			tile := newTile(from, true, nil)
			g.SetTile(from.X, from.Y, from.Z, tile)
			portal := mustItem(t, g, 1387, 0)
			var observed position.Position
			s.scripts.onItemMove = func(_ *Creature, item *Item, _ *Tile, add bool) uint32 {
				if item == portal && add {
					observed = item.Destination()
				}
				return 1
			}
			if ret, parent := g.AddTeleport(tile, portal, dest); ret != enums.RET_NOERROR || !parent ||
				portal.Tile() != tile || observed != dest || g.Map.TileAt(dest) != nil {
				t.Fatalf("teleport on floorless tile: ret=%d parent=%t target seen=%v", ret, parent, observed)
			}
			if ret, parent := g.AddTeleport(nil, mustItem(t, g, 1387, 0), dest); ret != enums.RET_NOTPOSSIBLE || parent {
				t.Errorf("teleport without tile: ret=%d parent=%t", ret, parent)
			}
			torch := mustItem(t, g, 2051, 0)
			if ret, parent := g.AddTeleport(tile, torch, dest); ret != enums.RET_NOTPOSSIBLE || parent {
				t.Fatalf("common type in AddTeleport: ret=%d parent=%t", ret, parent)
			}
			outer, bag := mustItem(t, g, 1987, 0), mustItem(t, g, 1987, 0)
			tile.InternalAddItem(outer)
			if ret, added := g.AddContainerItem(outer, bag); ret != enums.RET_NOERROR || !added {
				t.Fatalf("nest container: ret=%d added=%t", ret, added)
			}
			if ret, added := g.AddContainerItem(bag, torch); ret != enums.RET_NOERROR || !added {
				t.Fatalf("item aninhado: ret=%d adicionado=%t", ret, added)
			}
			virtual := mustItem(t, g, s.ids.plain, 0)
			virtual.SetVirtualParent()
			bagless := mustItem(t, g, s.ids.plain, 0)
			bagless.setWorldParent(nil, nil, s.pl("Alice"))
			if g.ItemParent(torch) != bag || g.ItemParent(bag) != outer || g.ItemParent(outer) != nil ||
				g.ItemParent(virtual) != nil || g.ItemParent(bagless) != nil {
				t.Error("immediate parent of item, tile, virtual cylinder or incorrect inventory")
			}
			torch.ensureExt().raid = &raidRun{refs: 2}
			r := torch.raidRun()
			if !g.ItemRaidUnref(torch) || r.refs != 1 || torch.raidRun() != nil ||
				g.ItemRaidUnref(torch) || r.refs != 1 || g.ItemParent(torch) != bag {
				t.Error("unref must release a link without removing container item")
			}

			removedInCallback := mustItem(t, g, 1387, 0)
			s.scripts.onItemMove = func(_ *Creature, item *Item, _ *Tile, add bool) uint32 {
				if item == removedInCallback && add {
					if ret := g.internalRemoveItem(item, -1); ret != enums.RET_NOERROR {
						t.Errorf("probe removal: ret=%d", ret)
					}
				}
				return 1
			}
			if ret, parent := g.AddTeleport(tile, removedInCallback, dest); ret != enums.RET_NOERROR || parent {
				t.Errorf("fatherless success after callback: ret=%d parent=%t", ret, parent)
			}
		})
	})

	t.Run("search", func(t *testing.T) {
		g := &Game{}
		from := pos(400, 400, 7)
		for _, tc := range []struct {
			to                           position.Position
			fromIsCreature, toIsCreature bool
			want                         string
		}{
			{pos(404, 404, 7), false, false, "is next to you"},
			{pos(404, 404, 7), false, true, "is standing next to you"},
			{pos(400, 400, 6), false, true, "is above "},
			{pos(400, 400, 6), true, false, "is above you"},
			{pos(400, 400, 8), false, false, "is below "},
			{pos(400, 400, 8), true, false, "is below you"},
			{pos(405, 400, 7), false, false, "is to the east"},
			{pos(409, 391, 6), true, true, "is on a higher level to the north-east"},
			{pos(499, 400, 8), false, false, "is on a lower level to the east"},
			{pos(500, 400, 8), false, false, "is far to the east"},
			{pos(675, 400, 8), false, false, "is very far to the east"},
		} {
			if got := g.SearchString(from, tc.to, tc.fromIsCreature, tc.toIsCreature); got != tc.want {
				t.Errorf("%v (fromIsCreature=%t, toIsCreature=%t): %q, expected %q",
					tc.to, tc.fromIsCreature, tc.toIsCreature, got, tc.want)
			}
		}
	})

	t.Run("player and path", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, p := e.s.g, e.s.pl("Alice")
			client := e.cl["Alice"]
			start := mark(client)
			g.SetPlayerPzLocked(p, true)
			g.SetPlayerPzLocked(p, true)
			if !p.IsPzLocked() {
				t.Error("PZ lock not turned on")
			}
			g.SetPlayerPzLocked(p, false)
			if p.IsPzLocked() || !slices.Equal(only(since(client, start), "icons:"), []string{"icons:8192", "icons:0"}) {
				t.Errorf("PZ icons: %v", only(since(client, start), "icons:"))
			}

			p.trade.phase = tradeAcknowledge
			p.chase, p.fight, p.secure = CHASEMODE_FOLLOW, FIGHTMODE_DEFENSE, SECUREMODE_OFF
			p.SetMarriagePartner(0xFEDCBA98)
			chase, fight, secure := g.PlayerModes(p)
			if g.PlayerTradeState(p) != 3 || chase != 1 || fight != 2 || secure != 1 || g.PlayerPartner(p) != 0xFEDCBA98 {
				t.Errorf("status: trade=%d modes=%d/%d/%d partner=%d",
					g.PlayerTradeState(p), chase, fight, secure, g.PlayerPartner(p))
			}

			to := pos(110, 108, 7)
			want := []position.Direction{position.SOUTH, position.SOUTH, position.SOUTH}
			if got, ok := g.CreaturePathTo(&p.Creature, to, -1); !ok || !slices.Equal(got, want) {
				t.Errorf("route: %v %t, expected %v", got, ok, want)
			}
			for _, tc := range []struct {
				to       position.Position
				distance int32
			}{{to, 1}, {pos(110, 105, 6), -1}, {p.Position(), -1}} {
				if got, ok := g.CreaturePathTo(&p.Creature, tc.to, tc.distance); ok || len(got) != 0 {
					t.Errorf("%v limit %d: %v %t, expected without path", tc.to, tc.distance, got, ok)
				}
			}
			if !g.IsSightClear(p.Position(), to, true) ||
				g.IsSightClear(pos(500, 500, 7), pos(500, 500, 6), true) ||
				!g.IsSightClear(pos(500, 500, 7), pos(500, 500, 6), false) {
				t.Error("vision per floor")
			}

			target := monsterOf(t, g, pos(110, 106, 7))
			old := monsterOf(t, g, pos(109, 106, 7))
			hooks := &gateFollowScripts{recScripts: e.s.scripts, allowed: true}
			g.Scripts = hooks
			p.assignAttacked(old)
			if !g.PlayerFollowCreature(p.ID(), target.ID()) || p.followed != target || p.attacked != nil ||
				hooks.calls != 1 || hooks.target != target {
				t.Error("follow should drop the attack, call onFollow and accept visible target")
			}
			hooks.allowed = false
			p.assignAttacked(old)
			if g.PlayerFollowCreature(p.ID(), target.ID()) || p.followed != nil || p.attacked != nil || hooks.calls != 2 {
				t.Error("onFollow veto must cancel follow and return false")
			}
			if g.PlayerFollowCreature(^uint32(0), target.ID()) || hooks.calls != 2 {
				t.Error("player absent must return false and do not call onFollow")
			}
		})
	})

	t.Run("stages", func(t *testing.T) {
		g := &Game{}
		if entries, enabled := g.ExperienceStageList(); enabled || len(entries) != 0 {
			t.Fatalf("off stages: %v %t", entries, enabled)
		}
		g.Config = testConfig(t, "experienceStages = true")
		path := filepath.Join(t.TempDir(), "stages.xml")
		xml := `<stages><world multiplier="2">
			<stage minlevel="-2" maxlevel="-1" multiplier="1.1"/>
			<stage minlevel="2" maxlevel="4" multiplier="2"/>
			<stage minlevel="3" maxlevel="3" multiplier="2.5"/>
			<stage minlevel="9" multiplier="1.25"/>
		</world></stages>`
		if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
			t.Fatal(err)
		}
		var err error
		g.Stages, _, err = datapack.LoadStages(path, true, 0)
		if err != nil {
			t.Fatal(err)
		}
		g.noteStageZero(uint32(0xFFFFFFFD)) // The stage key is -3 in the original signed map.
		if g.ExperienceStage(6, 1) != 0 || g.ExperienceStage(10, 1) != 2.5 {
			t.Fatal("fixture: gap should insert zero and the level above the last uses the final multiplier")
		}
		want := []ExperienceStageEntry{{-3, 0}, {-2, 2.2}, {-1, 2.2}, {2, 4}, {3, 5}, {4, 4}, {6, 0}, {9, 2.5}}
		got, enabled := g.ExperienceStageList()
		if !enabled || !slices.Equal(got, want) {
			t.Fatalf("stages: %v %t, expected %v", got, enabled, want)
		}
		got[0].Multiplier = 99
		if again, _ := g.ExperienceStageList(); !slices.Equal(again, want) {
			t.Errorf("previous query changed the stages: %v", again)
		}
	})
}
