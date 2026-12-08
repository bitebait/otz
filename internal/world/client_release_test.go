// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestPlayerDiscard(t *testing.T) {
	for _, mode := range []string{"logout", "virtual"} {
		t.Run(mode, func(t *testing.T) {
			s := newScenario(t, "")
			record := s.record(1, pos(110, 105, 7))
			record.Inventory = []persist.ItemRecord{
				{Slot: int32(SLOT_HEAD), ID: 2461, Count: 1},
				{Slot: int32(SLOT_BACKPACK), ID: 1988, Count: 1, Items: []persist.ItemRecord{{ID: 2148, Count: 1}}},
			}
			s.store.add("Alice", record)
			if mode == "logout" {
				s.login("Alice", 10)
			}
			s.must(func() {
				g := s.g
				p := g.PlayerByName("Alice")
				if mode == "virtual" {
					p, _ = g.loadVirtualPlayer("Alice")
				}
				if p == nil || p.inventory[SLOT_HEAD] == nil {
					t.Error("fixture: player or inventory item missing")
					return
				}
				helmet, backpack := p.inventory[SLOT_HEAD], p.inventory[SLOT_BACKPACK]
				depot := p.depot(1)
				if helmet.parentPlayer() != p || backpack == nil || len(backpack.Contents()) != 1 ||
					depot == nil || depot.ext.depotOwner != p || len(depot.Contents()) != 1 {
					t.Error("fixture: Missing inventory or depot owners")
					return
				}
				coin, depotChest := backpack.Contents()[0], depot.Contents()[0]
				p.abilityEnabled[SLOT_HEAD] = true
				p.setWriteItem(helmet, 32)
				// Isolate transfer-container cleanup from normal trade teardown.
				transfer := g.newItem(uint16(enums.ITEM_LOCKER), 0, kindContainer)
				transfer.setParentPlayer(p)
				p.transferContainer = transfer

				vs := &vsched{}
				g.sched = vs
				calls := 0
				p.setNextWalkActionTask(&walkTask{delay: 50 * time.Millisecond, fn: func() { calls++ }})
				if mode == "logout" {
					p.onWalkComplete()
					s.store.failSaves = 3
					event := p.walkTaskEvent
					if event == 0 || g.RemoveCreature(&p.Creature) || p.IsRemoved() ||
						p.writeItem != helmet || helmet.parentPlayer() != p || p.walkTaskEvent != event {
						t.Error("save failure should keep player, inventory, window and scheduled action")
						return
					}
					if !g.RemoveCreature(&p.Creature) {
						t.Error("fixture: did not complete the logout")
						return
					}
					if g.PlayerByName("Alice") != nil || !p.IsRemoved() {
						t.Error("logout left the player online")
					}
					saved, ok := s.store.LoadPlayer("Alice", false)
					if !ok || len(saved.Inventory) != 2 || saved.Inventory[0].ID != 2461 ||
						len(saved.Inventory[1].Items) != 1 || saved.Inventory[1].Items[0].ID != 2148 ||
						len(saved.Depots) != 1 || saved.Depots[0].Slot != 1 || len(saved.Depots[0].Items) != 1 {
						t.Error("logout must save inventory and depot before disposal")
					}
					p.ReleaseClient(p.client) // This fake client has no protocol close queue.
				} else {
					g.releaseVirtual(p)
				}
				if _, used := g.usedAutoIDs[p.autoID]; used {
					t.Error("discard withheld automatic ID")
				}

				if p.writeItem != nil || p.maxWriteLen != 0 {
					t.Error("discard withheld the writing item")
				}
				if p.inventory[SLOT_HEAD] != nil || helmet.parentPlayer() != nil || p.abilityEnabled[SLOT_HEAD] {
					t.Error("discard retained slot, item parent or inventory ability")
				}
				if p.inventory[SLOT_BACKPACK] != nil || backpack.HasParent() || coin.HasParent() || len(backpack.Contents()) != 0 {
					t.Error("discard withheld the backpack or its contents")
				}
				if p.transferContainer != nil || transfer.HasParent() {
					t.Error("disposal withheld the parent of the transfer container")
				}
				if len(p.depots) != 0 || depot.ext.depotOwner != nil || depotChest.HasParent() || len(depot.Contents()) != 0 {
					t.Error("discard retained the depot reference or owner")
				}
				if p.walkTask != nil || p.walkTaskEvent != 0 {
					t.Error("discard retained task or walking event")
				}
				vs.advance(50)
				if calls != 0 {
					t.Error("walk action performed after discarding")
				}
			})
		})
	}
}

func TestDeathDiscardsAfterClientRelease(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		p := s.pl("Alice")
		prepareVictim(p)
		if !g.creatureOnDeath(&p.Creature) || !p.IsRemoved() {
			t.Fatal("death must take Alice off the map")
		}
		bag := p.inventory[SLOT_BACKPACK]
		if bag == nil || bag.ID != 1987 || !bag.HasParent() {
			t.Fatal("the re-entry window must keep the death bag linked to the player")
		}
		p.ReleaseClient(&recClient{})
		if p.inventory[SLOT_BACKPACK] != bag || !bag.HasParent() {
			t.Error("an alien session ruled out the death bag")
		}
		if _, reserved := g.usedAutoIDs[p.autoID]; !reserved {
			t.Error("the player still associated with the session lost the ID reserve")
		}
		p.ReleaseClient(clients["Alice"])
		if p.HasClient() || p.inventory[SLOT_BACKPACK] != nil || bag.HasParent() {
			t.Error("the release of the session withheld the client or the death bag")
		}
		if _, reserved := g.usedAutoIDs[p.autoID]; reserved {
			t.Error("session release withheld ID")
		}
		g.usedAutoIDs[p.autoID] = struct{}{} // Simulate another creature reusing the auto ID.
		p.ReleaseClient(clients["Alice"])
		if _, reserved := g.usedAutoIDs[p.autoID]; !reserved {
			t.Error("repeated release deleted the new ID reserve")
		}
	})
}
