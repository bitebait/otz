// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestLuaBindingsExposeInitialWorldAndRegisterAcrossBoot860(t *testing.T) {
	t.Run("pregame", func(t *testing.T) {
		h := host{&Server{}}
		from, above := position.New(100, 100, 7), position.New(100, 100, 6)
		if got := h.WorldLight(); got != (enums.LightInfo{Level: 250, Color: 0xD7}) ||
			h.WorldCreatureCount(3) != 0 || h.IsSightClear(from, above, true) ||
			!h.IsSightClear(from, above, false) || h.SearchString(from, above, true, false) != "is above you" {
			t.Fatal("queries should see the initial world during libs load")
		}
		if list, enabled := h.ExperienceStageList(); len(list) != 0 || enabled {
			t.Fatalf("stages before Game = %v, qualified %t", list, enabled)
		}

		missing := hPlayer{}
		h.SetPlayerPzLocked(missing, true)
		chase, fight, secure := h.PlayerModes(missing)
		if chase != 0 || fight != 0 || secure != 0 || h.PlayerTradeState(missing) != 0 || h.PlayerPartner(missing) != 0 {
			t.Fatal("Player adapters must treat the null pointer")
		}
	})

	aliceSeed := levelEightKnight
	aliceSeed.items = [][3]int{{int(world.SLOT_BACKPACK), 1987, 1}}
	w := startObservedGame(t, observedGameConfig{
		config:          "experienceStages = true\n",
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(aliceSeed, levelEightKnight, [][2]int32{{1, 0}, {2, 0}}, nil),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	a, b := alice.V.Self, bob.V.Self
	from := w.players["Alice"].pos
	east, raidAt := position.New(from.X+1, from.Y, from.Z), position.New(from.X+2, from.Y, from.Z)

	check := func(t *testing.T, code string) {
		t.Helper()
		var err error
		w.onQueue(func(*world.Game) {
			in := w.s.Scripts.TalkActions.Interface()
			if !in.ReserveEnv() {
				err = fmt.Errorf("environment Lua unavailable")
				return
			}
			defer in.ReleaseEnv()
			prefix := fmt.Sprintf(
				"local a, b = %d, %d\nlocal p = {x = %d, y = %d, z = %d}\n"+
					"local east = {x = p.x + 1, y = p.y, z = p.z}\nlocal raidTile = {x = p.x + 2, y = p.y, z = p.z}\n",
				a, b, from.X, from.Y, from.Z)
			err = in.State().DoString(prefix + code)
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("entity identity", func(t *testing.T) {
		var ok bool
		w.onQueue(func(g *world.Game) {
			lookup := w.s.scriptDeps.EntityLookup
			player := g.PlayerByID(a)
			wrapped := lookup.WrapPlayer(player)
			playerCreature := lookup.WrapCreature(&player.Creature)
			plain := new(world.Creature)
			wrappedPlain := lookup.WrapCreature(plain)
			ok = lookup.WrapCreature(nil) == nil && lookup.WrapPlayer(nil) == nil &&
				unwrapCreature(nil) == nil && unwrapPlayer(nil) == nil &&
				wrappedPlain.AsPlayer() == nil && unwrapCreature(wrappedPlain) == plain &&
				playerCreature == wrapped && playerCreature.AsPlayer() == wrapped &&
				unwrapCreature(playerCreature) == &player.Creature && unwrapPlayer(wrapped) == player
		})
		if !ok {
			t.Fatal("adapters must preserve identity and nil results")
		}
	})

	t.Run("world", func(t *testing.T) {
		check(t, `
			assert(getWorldCreatures(0) == 2)
			assert(getWorldCreatures(1) == 0 and getWorldCreatures(2) == 0)
			assert(getWorldCreatures(3) == 2 and getWorldCreatures(4) == false)
			local level, color = getWorldLight()
			assert(level == 250 and color == 215)
			local stages = getExperienceStageList()
			assert(#stages == 101 and stages[1].level == 1 and stages[1].multiplier == 7)
			assert(stages[101].level == 101 and stages[101].multiplier == 5)
			assert(getSearchString(p, east, false, false) == "is next to you")
			assert(getSearchString(p, east, true, true) == "is standing next to you")
		`)
	})

	t.Run("path and follow", func(t *testing.T) {
		check(t, fmt.Sprintf(`
			local dirs = getCreaturePathTo(a, east, -1)
			assert(#dirs == 1 and dirs[1] == %d)
			assert(getCreaturePathTo(a, p, -1) == false)
			assert(getCreaturePathTo(0, east, -1) == nil)
			assert(isSightClear(p, east, true))
			assert(not isSightClear(p, {x = p.x, y = p.y, z = p.z - 1}, true))
			assert(doPlayerFollowCreature(a, b))
			assert(doPlayerFollowCreature(a, 0) == false)
		`, position.EAST))
	})

	t.Run("player", func(t *testing.T) {
		w.onQueue(func(g *world.Game) {
			g.PlayerSetFightModes(a, world.FIGHTMODE_DEFENSE, world.CHASEMODE_FOLLOW, world.SECUREMODE_OFF)
			g.PlayerByID(a).SetMarriagePartner(0xFEDCBA98)
		})
		check(t, `
			local modes = getPlayerModes(a)
			assert(modes.chase == 1 and modes.fight == 2 and modes.secure == 1)
			assert(getPlayerPartner(a) == 4275878552)
			assert(getPlayerTradeState(a) == 0 and getPlayerTradeState(b) == 0)
			assert(doPlayerSetPzLocked(a, true))
		`)
		if _, err := alice.Wait(func(e testclient.Event) bool {
			return e.Op == 0xA2 && e.Value&uint32(enums.ICON_PZ) != 0
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("Icon PZ 8.60: %v", err)
		}
		check(t, `assert(doPlayerSetPzLocked(a, false))`)
		if _, err := alice.Wait(func(e testclient.Event) bool {
			return e.Op == 0xA2 && e.Value&uint32(enums.ICON_PZ) == 0
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("removal of icon PZ 8.60: %v", err)
		}

		sprite := gameTestItemSprite(w.gameSessionFixture, 1987)
		if err := alice.RequestTrade(testclient.InventoryPos(int(world.SLOT_BACKPACK)), sprite, 0, b); err != nil {
			t.Fatal(err)
		}
		if _, err := alice.Wait(func(e testclient.Event) bool {
			return e.Op == 0x7D && len(e.TradeItems) == 1 && e.TradeItems[0].ClientID == sprite
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("Exchange offer 8.60: %v", err)
		}
		check(t, `assert(getPlayerTradeState(a) == 1 and getPlayerTradeState(b) == 3)`)
		if err := alice.CloseTrade(); err != nil {
			t.Fatal(err)
		}
		if _, err := bob.WaitOp(0x7F, loginCastProbeTimeout); err != nil {
			t.Fatalf("close of trade 8.60: %v", err)
		}
	})

	t.Run("item and teleport", func(t *testing.T) {
		check(t, `
			local bag = doCreateItem(1987, 1, east)
			assert(bag > 0 and getItemParent(bag).uid == 0)
			local child = doAddContainerItem(bag, 2051)
			local parent = getItemParent(child)
			assert(parent.uid == bag and parent.itemid == 1987)
			assert(not doItemRaidUnref(child))

			local portal = doCreateTeleport(1387, p, east)
			assert(type(portal) == "number" and getTileItemById(east, 1387).uid == portal)
			assert(doCreateTeleport(2051, p, east) == false)
		`)
		w.onQueue(func(g *world.Game) {
			for _, it := range g.Map.TileAt(east).Items() {
				if it.IsTeleport() && it.Destination() == from {
					return
				}
			}
			t.Error("Teleport to destination Lua was not placed on the tile")
		})
	})

	t.Run("raid item", func(t *testing.T) {
		dir := t.TempDir()
		index := filepath.Join(dir, "raids.xml")
		body := fmt.Sprintf(`<raid><itemspawn delay="50" id="2051" subType="1" x="%d" y="%d" z="%d"/></raid>`, raidAt.X, raidAt.Y, raidAt.Z)
		if err := os.WriteFile(filepath.Join(dir, "probe.xml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		list := `<raids><raid name="probe" file="probe.xml" interval2="1" margin="0" reftype="block" ref="yes"/></raids>`
		if err := os.WriteFile(index, []byte(list), 0o600); err != nil {
			t.Fatal(err)
		}
		catalog, warnings, err := datapack.LoadRaids(index)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("Raid catalogue: %v, %v", err, warnings)
		}
		w.onQueue(func(g *world.Game) {
			g.SetRaids(catalog)
			if started, missing := g.ExecuteRaid("probe"); !started || missing {
				t.Errorf("raid did not start: started=%t missing=%t", started, missing)
			}
		})
		if _, err := alice.Wait(func(e testclient.Event) bool {
			return e.Op == 0x6A && e.Pos == raidAt && e.Thing != nil && e.Thing.Item != nil
		}, loginCastProbeTimeout); err != nil {
			t.Fatalf("8.60 raid item: %v", err)
		}
		check(t, `
			local item = getTileItemById(raidTile, 2051)
			assert(item.uid > 0 and doItemRaidUnref(item.uid))
			assert(not doItemRaidUnref(item.uid) and getTileItemById(raidTile, 2051).uid == item.uid)
		`)
	})

	stats := w.s.scriptDeps.Binder.Stats()
	if stats.Total != 385 || stats.Implemented != 385 || stats.Stubs != 0 {
		t.Fatalf("Central records Lua = %+v, pending %v", stats, w.s.scriptDeps.Binder.Pending())
	}
}
