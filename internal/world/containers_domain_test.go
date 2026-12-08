// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestCloneContainerContents(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)

	box := mustItem(t, g, id.container, 0)
	inner := mustItem(t, g, id.container, 0)
	leaf := mustItem(t, g, id.stack, 10)
	leaf.attrs.SetString("k", "v")
	plain := mustItem(t, g, id.plain, 0)
	box.AddItem(inner)
	box.AddItem(plain)
	inner.AddItem(leaf)

	c := box.Clone()
	got := c.Contents()
	if len(got) != 2 || got[0].ID != inner.ID || got[1].ID != plain.ID {
		t.Fatalf("clone content = %v", got)
	}
	if got[0] == inner || got[1] == plain {
		t.Error("clone reused the original item's children")
	}
	if got[0].parentContainer() != c || got[1].parentContainer() != c {
		t.Error("parent of cloned children is not the clone")
	}
	cl := got[0].Contents()
	if len(cl) != 1 || cl[0] == leaf || cl[0].ItemCount() != 10 || cl[0].parentContainer() != got[0] {
		t.Fatalf("cloned grandchild item = %v", cl)
	}
	if v, _ := cl[0].attrs.String("k"); v != "v" {
		t.Error("the grandchild item lost its attributes")
	}
	cl[0].attrs.SetString("k", "w")
	if v, _ := leaf.attrs.String("k"); v != "v" {
		t.Error("the clone shares the grandchild item's attributes")
	}
	if len(inner.Contents()) != 1 || len(box.Contents()) != 2 {
		t.Error("original changed")
	}

	dp := mustItem(t, g, id.depot, 0)
	dp.AddItem(mustItem(t, g, id.plain, 0))
	if dc := dp.Clone(); len(dc.Contents()) != 1 {
		t.Errorf("depot clone has %d children", len(dc.Contents()))
	}
	if len(mustItem(t, g, id.container, 0).Clone().Contents()) != 0 {
		t.Error("empty container clone")
	}
}

// itemRec builds a persisted item with children in ascending SID order.
// See player_load.go:193-197.
func itemRec(slot int32, id uint16, count uint16, kids ...persist.ItemRecord) persist.ItemRecord {
	return persist.ItemRecord{Slot: slot, ID: id, Count: count, Items: kids}
}

func dfScenario(t *testing.T, inv ...persist.ItemRecord) (*scenario, *recClient) {
	s := newScenario(t, "loginProtectionPeriod = 0\n"+useCfg)
	wireActions(s)
	rec := s.record(1, pos(110, 105, 7))
	rec.Cap = 400
	rec.Inventory = inv
	s.store.add("Alice", rec)
	c := s.login("Alice", 10)
	if c.accepted == 0 {
		t.Fatalf("login: %v", c.events())
	}
	return s, c
}

func contentIDs(c *Item) string {
	var ids []uint16
	for _, o := range c.Contents() {
		ids = append(ids, o.ID)
	}
	return fmt.Sprint(ids)
}

const (
	bootsID  = 2195
	bootsSpr = 3079
	arrowsID = 2544
	arrowSpr = 3447
	bagID    = 1988
	bagSpr   = 2854
)

func slotPos(s Slot) position.Position { return position.New(0xFFFF, uint16(s), 0) }

func moveScenario(t *testing.T) (*scenario, map[string]*recClient) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	wireActions(s)
	return s, cl
}

func (g *Game) setNextActionNow(p *Player) { p.nextAction = 0 }
