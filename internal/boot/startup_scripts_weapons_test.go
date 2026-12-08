// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// A flat arena isolates weapon checks from ambient encounters.
func writeWeaponArenaMap(t *testing.T, root string) string {
	t.Helper()
	dir := t.TempDir()
	const houses = "houses.xml"
	if err := os.WriteFile(filepath.Join(dir, houses), []byte("<houses/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := []byte{
		0, 0, 0, 0, otb.NodeStart, 0,
		2, 0, 0, 0, 200, 0, 200, 0, 3, 0, 0, 0, 15, 0, 0, 0, // OTBM header.
		otb.NodeStart, otbm.NodeMapData, otbm.AttrExtHouseFile, byte(len(houses)), 0,
	}
	data = append(data, houses...)
	data = append(data, otb.NodeStart, otbm.NodeTileArea, 100, 0, 100, 0, 7)
	for x := byte(0); x < 3; x++ {
		data = append(data, otb.NodeStart, otbm.NodeTile, x, 0, otbm.AttrItem, 106, 0, otb.NodeEnd) // Grass.
	}
	data = append(data, otb.NodeEnd, otb.NodeStart, otbm.NodeTowns,
		otb.NodeStart, otbm.NodeTown, 1, 0, 0, 0, 1, 0, 'A', 100, 0, 100, 0, 7,
		otb.NodeEnd, otb.NodeEnd, otb.NodeEnd, otb.NodeEnd)
	file := filepath.Join(dir, "arena.otbm")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	worldDir, err := filepath.EvalSymlinks(filepath.Join(root, "data", "world"))
	if err != nil {
		t.Fatal(err)
	}
	name, err := filepath.Rel(worldDir, file)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("mapName = %q\n", filepath.ToSlash(name))
}

func startWeaponTestArena(t *testing.T, root string) *observedGameFixture {
	t.Helper()
	return startObservedGame(t, observedGameConfig{
		config:          writeWeaponArenaMap(t, root),
		datapackRoot:    root,
		noAmbientSpawns: true,
		login:           []string{},
		place: func(s *Server) []gameTestCharacter {
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
				return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z)
			})
			if !ok {
				return nil
			}
			return []gameTestCharacter{{pos: gameTestPosition(x, y, z)}}
		},
	})
}

func weaponTestArenas(t *testing.T) func() *observedGameFixture {
	t.Helper()
	root := refRoot(t)
	t.Chdir(root)
	var arena *observedGameFixture
	logins := 0
	return func() *observedGameFixture {
		// Cap logins per arena so the connection flood guard stays active on loopback.
		const loginsPerArena = 8
		if logins%loginsPerArena == 0 {
			if arena != nil {
				arena.stop()
			}
			arena = startWeaponTestArena(t, root)
		}
		logins++
		return arena
	}
}

func loginWithEquippedWeapon(t *testing.T, arena *observedGameFixture, item, slot, vocation, level, mana int) (*observedGameFixture, *testclient.Game) {
	t.Helper()
	w := &observedGameFixture{gameSessionFixture: arena.gameSessionFixture, t: t, players: arena.players}
	tx, err := w.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	pos := w.players["Alice"].pos
	if _, err := tx.Exec(`UPDATE players SET level=?, vocation=?, mana=?, manamax=?, health=400, healthmax=400,
		experience=5000, maglevel=0, manaspent=0, soul=0, stamina=151200000, posx=?, posy=?, posz=?, conditions=X'' WHERE id=11`,
		level, vocation, mana, mana, pos.X, pos.Y, pos.Z); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE player_skills SET value=10, count=0 WHERE player_id=11`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM player_items WHERE player_id=11`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,?,?,1,X'')`, slot, item); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Register after the socket cleanup even if login fails while waiting for the map.
	defer t.Cleanup(func() {
		w.onQueue(func(g *world.Game) {
			if p := g.PlayerByName("Alice"); p != nil {
				g.KickPlayer(p.ID(), false)
			}
		})
		removedSessionWritesSettled(t, w.s)
		var loggedOut bool
		w.onQueue(func(g *world.Game) { loggedOut = g.PlayerByName("Alice") == nil })
		if !loggedOut {
			t.Error("Alice continued in the world after the arena logout")
		}
		delete(w.clients, "Alice")
	})
	c := w.login("Alice")
	w.syncClient(c)
	if stats := c.V.Stats; stats.MagicLevel != 0 || stats.MagicPercent != 0 {
		t.Fatalf("initial magic = %d (%d%%), expected 0 (0%%)", stats.MagicLevel, stats.MagicPercent)
	}
	for id, skill := range c.V.Skills {
		if skill != [2]uint8{10, 0} {
			t.Fatalf("initial skill %d = %v, expected [10 0]", id, skill)
		}
	}
	return w, c
}

func TestDatapackRodsDispatchWithEquippedWeaponRequirements860(t *testing.T) {
	nextArena := weaponTestArenas(t)
	for _, tc := range []struct {
		name                           string
		item, index, line, level, mana int
		projectile                     enums.ShootEffect
	}{
		{"snakebite", 2182, 1, 4, 7, 2, enums.SHOOT_EFFECT_SMALLEARTH},
		{"moonlight", 2186, 2, 7, 13, 3, enums.SHOOT_EFFECT_SMALLICE},
		{"necrotic", 2185, 3, 10, 19, 5, enums.SHOOT_EFFECT_DEATH},
		{"northwind", 8911, 4, 13, 22, 5, enums.SHOOT_EFFECT_ICE},
		{"terra", 2181, 5, 16, 26, 8, enums.SHOOT_EFFECT_SMALLEARTH},
		{"hailstorm", 2183, 6, 19, 33, 13, enums.SHOOT_EFFECT_SMALLICE},
		{"springsprout", 8912, 7, 22, 37, 13, enums.SHOOT_EFFECT_EARTH},
		{"underworld", 8910, 8, 25, 42, 13, enums.SHOOT_EFFECT_DEATH},
		{"dragonbreath", 2191, 10, 33, 13, 3, enums.SHOOT_EFFECT_FIRE},
		{"decay", 2188, 11, 36, 19, 5, enums.SHOOT_EFFECT_DEATH},
		{"draconia", 8921, 12, 39, 22, 5, enums.SHOOT_EFFECT_FIRE},
		{"cosmic", 2189, 13, 42, 26, 8, enums.SHOOT_EFFECT_ENERGY},
		{"inferno", 2187, 14, 45, 33, 13, enums.SHOOT_EFFECT_FIRE},
		{"starstorm", 8920, 15, 48, 37, 13, enums.SHOOT_EFFECT_ENERGY},
		{"voodoo", 8922, 16, 51, 42, 13, enums.SHOOT_EFFECT_DEATH},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arena := nextArena()
			from := arena.players["Alice"].pos
			to := from
			to.X += 2
			const (
				timeout = 4 * time.Second
				slot    = int(world.SLOT_RIGHT)
			)
			vocation := 2
			if tc.index >= 9 {
				vocation = 1
			}
			// The first shot leaves some mana, too little to fire again.
			initialMana := 2*tc.mana - 1
			w, c := loginWithEquippedWeapon(t, arena, tc.item, slot, vocation, tc.level, initialMana)
			if item := c.V.Inventory[slot]; item == nil || item.ClientID != gameTestItemSprite(w.gameSessionFixture, int32(tc.item)) {
				t.Fatalf("rod %d not equipped: %+v", tc.item, item)
			}
			if stats := c.V.Stats; int(stats.Level) != tc.level || int(stats.Mana) != initialMana {
				t.Fatalf("initial level/mana = %d/%d, expected %d/%d", stats.Level, stats.Mana, tc.level, initialMana)
			}

			var target uint32
			var placement world.MonsterCreateResult
			var calls []script.AuditCall
			t.Cleanup(func() {
				w.onQueue(func(g *world.Game) {
					w.s.Scripts.SetAuditObserver(nil)
					if creature := g.CreatureByID(target); creature != nil {
						g.RemoveCreature(creature)
					}
				})
			})
			w.onQueue(func(g *world.Game) {
				target, placement = g.CreateMonster("Orc", to, false, false)
				if placement == world.MonsterPlaced {
					g.CreatureByID(target).SetNoMove(true)
				}
				w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
					if call.Registration.Mechanism == "weapons" {
						calls = append(calls, call)
					}
				})
			})
			if placement != world.MonsterPlaced {
				t.Fatalf("Orc placement: %v", placement)
			}
			if _, err := c.Wait(func(testclient.Event) bool {
				return c.V.Creatures[target] != nil && c.V.CreaturePos[target] == to
			}, timeout); err != nil {
				t.Fatalf("Orc not visible at %v: %v", to, err)
			}
			if err := c.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			manaAfter := initialMana - tc.mana
			history := w.sendAndObserveGameAction(c, func() error { return c.Attack(target) }, func(e testclient.Event) bool {
				return e.Op == 0xA0 && e.Stats != nil && int(e.Stats.Mana) == manaAfter
			})
			if firstMatchingGameEvent(history["Alice"], func(e testclient.Event) bool {
				return e.Op == 0x85 && e.Old == from && e.Pos == to && e.Value == uint32(tc.projectile)
			}) < 0 {
				t.Fatalf("rod %d: projectile %v from %v to %v absent\n%s", tc.item, tc.projectile, from, to, formatGameEventHistory(history["Alice"]))
			}
			if err := c.Attack(0); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WaitOp(0xA3, timeout); err != nil {
				t.Fatalf("Target cancellation: %v", err)
			}

			want := script.AuditRegistration{
				Mechanism: "weapons", Selector: script.AuditSelector{Kind: "itemid", ID: int32(tc.item)},
				XMLFile: "data/weapons/weapons.xml", XMLLine: tc.line, XMLIndex: tc.index,
				Callback: "default", Mode: script.AuditNative,
			}
			var observed []script.AuditCall
			w.onQueue(func(*world.Game) { observed = append(observed, calls...) })
			if len(observed) != 2 || observed[0].Phase != script.AuditEnter || observed[1].Phase != script.AuditExit ||
				observed[0].ID == 0 || observed[0].ID != observed[1].ID {
				t.Fatalf("Rod %d: expected an Enter/Exit pair, received %+v", tc.item, observed)
			}
			for _, call := range observed {
				if call.Registration != want || call.Position != to || call.Error != "" || call.Result != nil {
					t.Fatalf("Order: %+v, expected %+v in %v", call, want, to)
				}
				data, err := json.Marshal(call)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("Script call: %s", data)
			}
		})
	}
}

func TestDatapackSwordsDispatchAndAffectTargets860(t *testing.T) {
	nextArena := weaponTestArenas(t)
	const (
		timeout     = 4 * time.Second
		knight      = 4
		eliteKnight = 8
		druid       = 2
		roll        = 8
	)
	for _, tc := range []struct {
		id, index, line int
		minLevel, level int
		slot            world.Slot
		knightFamily    bool
	}{
		{2413, 17, 56, 0, 20, world.SLOT_RIGHT, true},
		{7385, 18, 59, 20, 19, world.SLOT_RIGHT, false},
		{2377, 19, 60, 20, 19, world.SLOT_RIGHT, false},
		{11303, 20, 61, 20, 20, world.SLOT_FEET, false},
		{7408, 21, 62, 25, 24, world.SLOT_RIGHT, false},
		{7449, 22, 63, 25, 24, world.SLOT_RIGHT, true},
		{2392, 23, 66, 30, 29, world.SLOT_RIGHT, false},
		{2407, 24, 67, 30, 29, world.SLOT_RIGHT, false},
		{2438, 25, 68, 30, 29, world.SLOT_RIGHT, false},
		{7407, 26, 69, 30, 29, world.SLOT_RIGHT, true},
		{7406, 27, 72, 35, 34, world.SLOT_RIGHT, true},
		{2451, 28, 75, 35, 34, world.SLOT_RIGHT, false},
		{7404, 29, 76, 40, 39, world.SLOT_RIGHT, false},
		{7386, 30, 77, 40, 39, world.SLOT_RIGHT, false},
		{2446, 31, 78, 45, 44, world.SLOT_RIGHT, false},
		{7402, 32, 79, 45, 44, world.SLOT_RIGHT, true},
		{7383, 33, 82, 50, 49, world.SLOT_RIGHT, false},
		{7391, 34, 83, 50, 49, world.SLOT_RIGHT, false},
		{11300, 35, 84, 50, 50, world.SLOT_RIGHT, false},
		{11301, 36, 85, 55, 55, world.SLOT_ARMOR, false},
		{7416, 37, 86, 55, 54, world.SLOT_RIGHT, false},
		{2393, 38, 87, 55, 54, world.SLOT_RIGHT, true},
		{7384, 39, 90, 60, 59, world.SLOT_RIGHT, false},
		{7382, 40, 91, 60, 59, world.SLOT_RIGHT, true},
		{7417, 41, 94, 65, 64, world.SLOT_RIGHT, true},
		{7403, 42, 98, 65, 64, world.SLOT_RIGHT, true},
		{7418, 43, 102, 70, 69, world.SLOT_RIGHT, false},
		{7405, 44, 103, 70, 69, world.SLOT_RIGHT, false},
		{7390, 45, 104, 75, 74, world.SLOT_RIGHT, false},
		{6528, 46, 105, 75, 74, world.SLOT_RIGHT, true},
		{2400, 47, 108, 80, 79, world.SLOT_RIGHT, false},
		{8930, 48, 109, 100, 99, world.SLOT_RIGHT, false},
		{8932, 49, 110, 100, 99, world.SLOT_RIGHT, false},
		{2408, 50, 111, 120, 119, world.SLOT_RIGHT, true},
		{8931, 51, 114, 140, 139, world.SLOT_RIGHT, false},
		{2390, 52, 115, 140, 139, world.SLOT_RIGHT, true},
		{7745, 53, 120, 50, 49, world.SLOT_RIGHT, false},
		{7746, 54, 121, 60, 59, world.SLOT_RIGHT, false},
		{7747, 55, 122, 35, 34, world.SLOT_RIGHT, true},
		{7748, 56, 125, 45, 44, world.SLOT_RIGHT, true},
		{7764, 57, 129, 50, 49, world.SLOT_RIGHT, false},
		{7765, 58, 130, 60, 59, world.SLOT_RIGHT, false},
		{7766, 59, 131, 35, 34, world.SLOT_RIGHT, true},
		{7767, 60, 134, 45, 44, world.SLOT_RIGHT, true},
		{7855, 61, 138, 50, 49, world.SLOT_RIGHT, false},
		{7856, 62, 139, 60, 59, world.SLOT_RIGHT, false},
		{7857, 63, 140, 35, 34, world.SLOT_RIGHT, true},
		{7858, 64, 143, 45, 44, world.SLOT_RIGHT, true},
		{7870, 65, 147, 50, 49, world.SLOT_RIGHT, false},
		{7871, 66, 148, 60, 59, world.SLOT_RIGHT, false},
		{7872, 67, 149, 35, 34, world.SLOT_RIGHT, true},
		{7873, 68, 152, 45, 44, world.SLOT_RIGHT, true},
		{2429, 69, 157, 20, 19, world.SLOT_RIGHT, false},
		{2435, 70, 158, 20, 19, world.SLOT_RIGHT, false},
		{2425, 71, 159, 20, 19, world.SLOT_RIGHT, false},
		{2430, 72, 160, 25, 24, world.SLOT_RIGHT, false},
		{2387, 73, 161, 25, 24, world.SLOT_RIGHT, false},
		{2381, 74, 162, 25, 24, world.SLOT_RIGHT, false},
		{2440, 75, 163, 25, 24, world.SLOT_RIGHT, false},
		{2426, 76, 164, 25, 24, world.SLOT_RIGHT, false},
		{11317, 77, 165, 25, 25, world.SLOT_RIGHT, false},
		{3962, 78, 166, 30, 29, world.SLOT_RIGHT, false},
		{7454, 79, 167, 30, 29, world.SLOT_RIGHT, true},
		{2432, 80, 170, 35, 34, world.SLOT_RIGHT, false},
		{7380, 81, 171, 35, 34, world.SLOT_RIGHT, true},
		{7456, 82, 174, 35, 34, world.SLOT_RIGHT, false},
		{7419, 83, 175, 40, 39, world.SLOT_RIGHT, false},
		{7413, 84, 176, 40, 39, world.SLOT_RIGHT, true},
		{7412, 85, 179, 45, 44, world.SLOT_RIGHT, false},
		{7436, 86, 180, 45, 44, world.SLOT_RIGHT, false},
		{7411, 87, 181, 50, 49, world.SLOT_RIGHT, false},
		{2447, 88, 182, 50, 49, world.SLOT_RIGHT, false},
		{7388, 89, 183, 55, 54, world.SLOT_RIGHT, false},
		{2427, 90, 184, 55, 54, world.SLOT_RIGHT, false},
		{7389, 91, 185, 60, 59, world.SLOT_RIGHT, false},
		{2414, 92, 186, 60, 59, world.SLOT_RIGHT, false},
		{11299, 93, 187, 60, 60, world.SLOT_RIGHT, false},
		{7433, 94, 188, 65, 64, world.SLOT_RIGHT, false},
		{2454, 95, 189, 65, 64, world.SLOT_RIGHT, true},
		{2443, 96, 192, 70, 69, world.SLOT_RIGHT, false},
		{7420, 97, 193, 70, 69, world.SLOT_RIGHT, false},
		{7434, 98, 194, 75, 74, world.SLOT_RIGHT, false},
		{6553, 99, 195, 75, 74, world.SLOT_RIGHT, false},
		{7455, 100, 196, 80, 79, world.SLOT_RIGHT, false},
		{7435, 101, 197, 85, 84, world.SLOT_RIGHT, false},
		{7453, 102, 198, 85, 84, world.SLOT_RIGHT, true},
		{2431, 103, 201, 90, 89, world.SLOT_RIGHT, false},
		{2415, 104, 202, 95, 94, world.SLOT_RIGHT, true},
		{8924, 105, 205, 110, 109, world.SLOT_RIGHT, false},
		{8926, 106, 206, 120, 119, world.SLOT_RIGHT, false},
		{8925, 107, 207, 130, 129, world.SLOT_RIGHT, false},
		{7749, 108, 209, 20, 20, world.SLOT_RIGHT, false},
		{7750, 109, 210, 25, 24, world.SLOT_RIGHT, false},
		{7751, 110, 211, 60, 59, world.SLOT_RIGHT, false},
		{7752, 111, 212, 35, 34, world.SLOT_RIGHT, true},
		{7753, 112, 215, 65, 64, world.SLOT_RIGHT, true},
		{7768, 113, 219, 20, 20, world.SLOT_RIGHT, false},
		{7769, 114, 220, 25, 24, world.SLOT_RIGHT, false},
		{7770, 115, 221, 60, 59, world.SLOT_RIGHT, false},
		{7771, 116, 222, 35, 34, world.SLOT_RIGHT, true},
		{7772, 117, 225, 65, 64, world.SLOT_RIGHT, true},
		{7859, 118, 229, 20, 20, world.SLOT_RIGHT, false},
		{7860, 119, 230, 25, 24, world.SLOT_RIGHT, false},
		{7861, 120, 231, 60, 59, world.SLOT_RIGHT, false},
		{7862, 121, 232, 35, 34, world.SLOT_RIGHT, true},
		{7863, 122, 235, 65, 64, world.SLOT_RIGHT, true},
		{7874, 123, 239, 20, 20, world.SLOT_RIGHT, false},
		{7875, 124, 240, 25, 24, world.SLOT_RIGHT, false},
		{7876, 125, 241, 60, 59, world.SLOT_RIGHT, false},
		{7877, 126, 242, 35, 34, world.SLOT_RIGHT, true},
		{7878, 127, 245, 65, 64, world.SLOT_RIGHT, true},
		{2423, 128, 250, 20, 19, world.SLOT_RIGHT, false},
		{7381, 129, 251, 20, 19, world.SLOT_RIGHT, false},
		{7425, 130, 252, 20, 19, world.SLOT_RIGHT, false},
		{7432, 131, 253, 20, 19, world.SLOT_RIGHT, false},
		{2434, 132, 254, 25, 24, world.SLOT_RIGHT, false},
		{7387, 133, 255, 25, 24, world.SLOT_RIGHT, false},
		{7379, 134, 256, 25, 24, world.SLOT_RIGHT, false},
		{7430, 135, 257, 30, 29, world.SLOT_RIGHT, false},
		{2436, 136, 258, 30, 29, world.SLOT_RIGHT, false},
		{7437, 137, 259, 30, 29, world.SLOT_RIGHT, false},
		{7424, 138, 260, 30, 29, world.SLOT_RIGHT, false},
		{7452, 139, 261, 30, 29, world.SLOT_RIGHT, true},
		{3961, 140, 264, 35, 34, world.SLOT_RIGHT, false},
		{2445, 141, 265, 35, 34, world.SLOT_RIGHT, false},
		{7451, 142, 266, 35, 34, world.SLOT_RIGHT, false},
		{7392, 143, 267, 35, 34, world.SLOT_RIGHT, false},
		{7426, 144, 268, 40, 39, world.SLOT_RIGHT, false},
		{2424, 145, 269, 45, 44, world.SLOT_RIGHT, false},
		{7427, 146, 270, 45, 44, world.SLOT_RIGHT, false},
		{2391, 147, 271, 50, 49, world.SLOT_RIGHT, true},
		{7410, 148, 275, 55, 54, world.SLOT_RIGHT, false},
		{7428, 149, 276, 55, 54, world.SLOT_RIGHT, true},
		{11302, 150, 280, 55, 55, world.SLOT_HEAD, true},
		{7415, 151, 284, 60, 59, world.SLOT_RIGHT, false},
		{7414, 152, 285, 60, 59, world.SLOT_RIGHT, true},
		{7421, 153, 289, 65, 64, world.SLOT_RIGHT, false},
		{2444, 154, 290, 65, 64, world.SLOT_RIGHT, false},
		{2452, 155, 291, 70, 69, world.SLOT_RIGHT, false},
		{7422, 156, 292, 70, 69, world.SLOT_RIGHT, false},
		{7429, 157, 293, 75, 74, world.SLOT_RIGHT, false},
		{2453, 158, 294, 75, 74, world.SLOT_RIGHT, false},
		{2437, 159, 295, 80, 79, world.SLOT_RIGHT, false},
		{7431, 160, 296, 80, 79, world.SLOT_RIGHT, false},
		{2421, 161, 297, 85, 84, world.SLOT_RIGHT, false},
		{7423, 162, 298, 85, 84, world.SLOT_RIGHT, true},
		{8928, 163, 302, 100, 99, world.SLOT_RIGHT, false},
		{8929, 164, 303, 100, 99, world.SLOT_RIGHT, true},
		{8927, 165, 307, 120, 119, world.SLOT_RIGHT, false},
		{7754, 166, 309, 20, 19, world.SLOT_RIGHT, false},
		{7755, 167, 310, 35, 34, world.SLOT_RIGHT, false},
		{7756, 168, 311, 60, 59, world.SLOT_RIGHT, false},
		{7757, 169, 312, 35, 34, world.SLOT_RIGHT, false},
		{7758, 170, 313, 50, 49, world.SLOT_RIGHT, true},
		{7773, 171, 318, 20, 19, world.SLOT_RIGHT, false},
		{7774, 172, 319, 35, 34, world.SLOT_RIGHT, false},
		{7775, 173, 320, 60, 59, world.SLOT_RIGHT, false},
		{7776, 174, 321, 35, 34, world.SLOT_RIGHT, false},
		{7777, 175, 322, 50, 49, world.SLOT_RIGHT, true},
		{7864, 176, 327, 20, 19, world.SLOT_RIGHT, false},
		{7865, 177, 328, 35, 34, world.SLOT_RIGHT, false},
		{7866, 178, 329, 60, 59, world.SLOT_RIGHT, false},
		{7867, 179, 330, 35, 34, world.SLOT_RIGHT, false},
		{7868, 180, 331, 50, 49, world.SLOT_RIGHT, true},
		{7879, 181, 336, 20, 19, world.SLOT_RIGHT, false},
		{7880, 182, 337, 35, 34, world.SLOT_RIGHT, false},
		{7881, 183, 338, 60, 59, world.SLOT_RIGHT, false},
		{7882, 184, 339, 35, 34, world.SLOT_RIGHT, false},
		{7883, 185, 340, 50, 49, world.SLOT_RIGHT, true},
	} {
		t.Run(strconv.Itoa(tc.id), func(t *testing.T) {
			arena := nextArena()
			to := arena.players["Alice"].pos
			to.X++
			w, c := loginWithEquippedWeapon(t, arena, tc.id, int(tc.slot), knight, tc.level, 0)
			if item := c.V.Inventory[int(tc.slot)]; item == nil || item.ClientID != gameTestItemSprite(w.gameSessionFixture, int32(tc.id)) {
				t.Fatalf("item %d missing in client slot %d: %+v", tc.id, tc.slot, item)
			}
			if got := int(c.V.Stats.Level); got != tc.level {
				t.Fatalf("Customer level = %d, expected %d", got, tc.level)
			}

			want := script.AuditRegistration{
				Mechanism: "weapons", Selector: script.AuditSelector{Kind: "itemid", ID: int32(tc.id)},
				XMLFile: "data/weapons/weapons.xml", XMLLine: tc.line, XMLIndex: tc.index,
				Callback: "default", Mode: script.AuditNative,
			}
			var active script.AuditRegistration
			var spec *world.WeaponSpec
			var weaponType enums.WeaponType
			var target uint32
			var initialHP int32
			var placement world.MonsterCreateResult
			var calls []script.AuditCall
			var previousNow func() int64
			var previousRoll func(int32, int32, tools.Distribution) int32
			var saved bool
			t.Cleanup(func() {
				w.onQueue(func(g *world.Game) {
					if saved {
						g.Now, g.CombatRandom = previousNow, previousRoll
					}
					w.s.Scripts.SetAuditObserver(nil)
					if creature := g.CreatureByID(target); creature != nil {
						g.RemoveCreature(creature)
					}
					for _, item := range slices.Clone(g.Map.TileAt(to).Items()) {
						if ret := g.RemoveItem(item, -1); ret != enums.RET_NOERROR {
							t.Errorf("Cleaning of item %d at %v: %v", item.ID, to, ret)
						}
					}
				})
			})
			w.onQueue(func(g *world.Game) {
				spec = g.Scripts.Weapon(uint16(tc.id))
				weaponType = g.Items.Get(int32(tc.id)).WeaponType
				for _, reg := range w.s.Scripts.AuditRegistrations() {
					if reg.Mechanism == want.Mechanism && reg.Selector == want.Selector {
						active = reg
						break
					}
				}
				target, placement = g.CreateMonster("Dog", to, false, false)
				if placement == world.MonsterPlaced {
					dog := g.CreatureByID(target)
					dog.SetNoMove(true)
					initialHP = dog.Health()
				}
				previousNow, previousRoll = g.Now, g.CombatRandom
				saved = true
				now := g.Now()
				g.Now = func() int64 { return now } // Prevent a second hit before cancellation.
				g.CombatRandom = func(lo, hi int32, dist tools.Distribution) int32 {
					if dist == tools.DistroNormal && lo == 0 {
						return min(roll, hi)
					}
					return lo
				}
				w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
					if call.Registration.Mechanism == "weapons" {
						calls = append(calls, call)
					}
				})
			})
			if active != want {
				t.Fatalf("active record = %+v, expected %+v", active, want)
			}
			if spec == nil || spec.Kind != world.WeaponMelee || spec.Scripted || !spec.Enabled ||
				spec.WieldUnproperly != (tc.id != 7749 && tc.id != 7768 && tc.id != 7859 && tc.id != 7874) || spec.Level != int32(tc.minLevel) {
				t.Fatalf("Node requirements %d: %+v", tc.index, spec)
			}
			// A weapon restricted to a vocation with promotion enabled must accept its promoted vocation too.
			if tc.knightFamily && (len(spec.Vocations) != 2 || !spec.Vocations[knight] || !spec.Vocations[eliteKnight]) ||
				!tc.knightFamily && len(spec.Vocations) != 0 {
				t.Fatalf("node %d: %v", tc.index, spec.Vocations)
			}
			if tc.id == 11300 || tc.id == 11301 || tc.id == 11317 || tc.id == 11299 || tc.id == 11302 {
				if weaponType != enums.WEAPON_NONE {
					t.Fatalf("Item type %d = %d, expected without weapon", tc.id, weaponType)
				}
			} else if tc.slot == world.SLOT_FEET {
				// items.xml defines 11303 as footwear with no weaponType. Selection checks hands
				// The item has a weapon registration, but occupies the feet slot. With both hands empty, the attack still uses fists.
				if weaponType != enums.WEAPON_NONE || c.V.Inventory[int(world.SLOT_RIGHT)] != nil || c.V.Inventory[int(world.SLOT_LEFT)] != nil {
					t.Fatalf("control 11303 requires shoes and empty hands, type = %d", weaponType)
				}
			} else if tc.index >= 128 && weaponType != enums.WEAPON_CLUB || tc.index >= 69 && tc.index < 128 && weaponType != enums.WEAPON_AXE || tc.index < 69 && weaponType != enums.WEAPON_SWORD {
				t.Fatalf("item type %d = %d, expected sword", tc.id, weaponType)
			}
			if placement != world.MonsterPlaced {
				t.Fatalf("Dog placement: %v", placement)
			}
			if _, err := c.Wait(func(testclient.Event) bool {
				return c.V.Creatures[target] != nil && c.V.CreaturePos[target] == to
			}, timeout); err != nil {
				t.Fatalf("Dog absent at %v: %v", to, err)
			}
			if err := c.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			cancel := func() {
				t.Helper()
				if err := c.Attack(0); err != nil {
					t.Fatal(err)
				}
				if _, err := c.WaitOp(0xA3, timeout); err != nil {
					t.Fatalf("Target cancellation: %v", err)
				}
			}
			if tc.knightFamily && tc.id != 11302 {
				pid := c.V.Self
				w.onQueue(func(g *world.Game) { g.PlayerByID(pid).SetVocation(druid) })
				if err := c.Attack(target); err != nil {
					t.Fatal(err)
				}
				// The quest log response confirms the attack reached the queue first.
				if err := c.RequestQuests(); err != nil {
					t.Fatal(err)
				}
				if _, err := c.WaitOp(0xF0, timeout); err != nil {
					t.Fatalf("quest log after attempt with druid: %v", err)
				}
				var hp int32
				var count int
				w.onQueue(func(g *world.Game) { hp, count = g.CreatureByID(target).Health(), len(calls) })
				if hp != initialHP || count != 0 {
					t.Fatalf("2413 with druid: life %d (initial %d), %d orders", hp, initialHP, count)
				}
				cancel()
				w.onQueue(func(g *world.Game) { g.PlayerByID(pid).SetVocation(knight) })
			}

			if err := c.Attack(target); err != nil {
				t.Fatal(err)
			}
			hit, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x84 && e.Pos == to }, timeout)
			if err != nil {
				t.Fatalf("%d attack damage absent: %v", tc.id, err)
			}
			cancel()
			var hp int32
			var observed []script.AuditCall
			w.onQueue(func(g *world.Game) {
				hp = g.CreatureByID(target).Health()
				observed = append(observed, calls...)
			})
			maxDamage := roll - 1 // Dog: 1 armor and up to 1 defense at the minimum roll.
			if tc.level < tc.minLevel {
				maxDamage = roll/2 - 1 // unproperly halves the hit before armor.
			}
			damage := int(initialHP - hp)
			physical := damage
			if tc.id == 2392 || tc.id == 2432 || tc.id >= 7745 && tc.id <= 7753 || tc.id >= 7764 && tc.id <= 7772 || tc.id >= 7855 && tc.id <= 7863 || tc.id >= 7870 && tc.id <= 7883 || tc.id >= 7754 && tc.id <= 7758 || tc.id >= 7773 && tc.id <= 7777 || tc.id >= 7864 && tc.id <= 7868 {
				physical -= roll // elemental damage separate from the physical hit
			}
			if (physical != maxDamage && physical != maxDamage-1) || hit.Text != strconv.Itoa(physical) {
				t.Fatalf("%d damage: packet %q, HP %d → %d, expected %d or %d", tc.id, hit.Text, initialHP, hp, maxDamage, maxDamage-1)
			}
			if tc.slot == world.SLOT_FEET || tc.id == 11300 || tc.id == 11301 || tc.id == 11317 || tc.id == 11299 || tc.id == 11302 {
				if len(observed) != 0 {
					t.Fatalf("item %d equipped in slot %d triggered a weapon callback: %+v", tc.id, tc.slot, observed)
				}
				t.Logf("node %d active, item %d in slot %d: handle damage %d in 8.60, zero dispatches", tc.index, tc.id, tc.slot, damage)
				return
			}
			if len(observed) != 2 || observed[0].Phase != script.AuditEnter || observed[1].Phase != script.AuditExit ||
				observed[0].ID == 0 || observed[0].ID != observed[1].ID {
				t.Fatalf("Sword %d: expected an Enter/Exit pair, received %+v", tc.id, observed)
			}
			for _, call := range observed {
				if call.Registration != want || call.Position != to || call.Error != "" || call.Result != nil {
					t.Fatalf("Order: %+v, expected %+v in %v", call, want, to)
				}
				data, err := json.Marshal(call)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("Script call: %s", data)
			}
		})
	}
}

func TestWeaponAttackRejectsInvalidTargetsWithoutDamageOrAmmoUse860(t *testing.T) {
	root := refRoot(t)
	t.Chdir(root)
	arena := writeWeaponArenaMap(t, root)
	for _, tc := range []struct {
		id           int
		miss, thrown bool
	}{{7364, true, false}, {2545, false, false}, {2546, false, false}, {7366, false, true}, {3965, false, true}, {7378, false, true}, {7367, false, true}, {2389, false, true}, {2399, false, true}} {
		t.Run(fmt.Sprint(tc.id), func(t *testing.T) {
			var ratPos position.Position
			roll := int32(1)
			if tc.miss {
				roll = 100
			}
			equip := [][3]int{{int(world.SLOT_RIGHT), 2456, 1}, {int(world.SLOT_AMMO), tc.id, 5}}
			slot := world.SLOT_AMMO
			if tc.thrown {
				equip = [][3]int{{int(world.SLOT_RIGHT), tc.id, 5}}
				slot = world.SLOT_RIGHT
			}
			w := startObservedGame(t, observedGameConfig{datapackRoot: root, config: arena, noAmbientSpawns: true, login: []string{"Alice"}, want: map[combatRollKey]int32{{1, 100, tools.DistroUniform}: roll}, place: func(s *Server) []gameTestCharacter {
				clean := unoccupiedCombatTile(s)
				x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z) })
				if !ok {
					return nil
				}
				ratPos = gameTestPosition(x+2, y, z)
				level := 30
				if tc.id == 7367 {
					level = 42
				}
				return []gameTestCharacter{{voc: 3, level: level, mana: 100, pos: gameTestPosition(x, y, z), items: equip}}
			}})
			a := w.clients["Alice"]
			var uid uint32
			w.onQueue(func(g *world.Game) {
				var res world.MonsterCreateResult
				uid, res = g.CreateMonster("Rat", ratPos, false, false)
				if res != world.MonsterPlaced {
					t.Errorf("Rat: %v", res)
					return
				}
				g.CreatureByID(uid).SetNoMove(true)
				g.MonsterRandom = func(lo, hi int32) int32 { return lo }
			})
			if t.Failed() {
				return
			}
			if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
				t.Fatal(err)
			}
			w.dice.arm()
			if err := a.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			if err := a.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, uid)...); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Wait(func(e testclient.Event) bool {
				return e.Op == 0x78 && e.Slot == int(slot) && e.Item != nil && e.Item.Count == 4
			}, 6*time.Second); err != nil {
				t.Fatalf("consumption of %d: %v; %s", tc.id, err, formatGameEventHistory(a.Hist))
			}
			if tc.miss {
				seen := w.dice.seen()
				found := false
				for _, roll := range seen {
					if roll == (combatRollKey{1, 100, tools.DistroUniform}) {
						found = true
					}
				}
				if !found || firstMatchingGameEvent(a.Hist, matchesGameOpcode(0x85)) < 0 {
					t.Errorf("without raffle or projectile of error: %v", seen)
				}
				w.onQueue(func(g *world.Game) {
					if hp := g.CreatureByID(uid).Health(); hp != 20 {
						t.Errorf("error caused damage: %d", hp)
					}
				})
			}
			if err := a.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)...); err != nil {
				t.Fatal(err)
			}
			if _, err := a.WaitOp(0xA3, 4*time.Second); err != nil {
				t.Fatal(err)
			}
		})
	}
}
