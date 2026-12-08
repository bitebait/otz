// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sort"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Multiply in 32 bits and sign-extend the wrapped result.
func itemWorth(it *Item) int64 {
	return int64(int32(uint32(it.ItemCount()) * it.Type().Worth))
}

// Inventory slot order and tile stack order determine which coins are visited first.
func cylItems(d cyl) []*Item {
	switch {
	case d.p != nil:
		var out []*Item
		for s := SLOT_FIRST; s < SLOT_LAST; s++ {
			if it := d.p.inventory[s]; it != nil {
				out = append(out, it)
			}
		}
		return out
	case d.c != nil:
		return d.c.Contents()
	}
	return nil
}

func (g *Game) getMoney(d cyl) uint64 {
	if !d.ok() {
		return 0
	}
	var total uint64
	var lists []*Item
	visit := func(it *Item) {
		if it.IsContainer() {
			lists = append(lists, it)
		} else if w := itemWorth(it); w != 0 {
			total += uint64(w)
		}
	}
	for _, it := range cylItems(d) {
		visit(it)
	}
	for len(lists) > 0 {
		c := lists[0]
		lists = lists[1:]
		for _, it := range c.Contents() {
			visit(it)
		}
	}
	return total
}

func (g *Game) removeMoney(d cyl, money int64, flags uint32) bool {
	if !d.ok() {
		return false
	}
	if money <= 0 {
		return true
	}
	type entry struct {
		worth int64
		item  *Item
	}
	var moneyMap []entry
	var lists []*Item
	var moneyCount int64
	visit := func(it *Item) {
		if it.IsContainer() {
			lists = append(lists, it)
		} else if w := itemWorth(it); w != 0 {
			moneyCount += w
			moneyMap = append(moneyMap, entry{w, it})
		}
	}
	for _, it := range cylItems(d) {
		visit(it)
	}
	for len(lists) > 0 {
		c := lists[0]
		lists = lists[1:]
		for _, it := range c.Contents() {
			visit(it)
		}
	}
	if moneyCount < money {
		return false
	}
	// Remove lower-value coins first, keeping insertion order for equal values.
	sort.SliceStable(moneyMap, func(i, j int) bool { return moneyMap[i].worth < moneyMap[j].worth })
	remaining := money
	for i, e := range moneyMap {
		from, ok := itemCyl(e.item)
		if !ok || !g.waitRentMove(from, cyl{}, e.item, nil) || !from.present(e.item) ||
			!e.item.canRemove() || itemWorth(e.item) != e.worth {
			return false
		}
		remaining -= e.worth
		if remaining <= 0 {
			moneyMap = moneyMap[:i+1]
			break
		}
	}
	for _, e := range moneyMap {
		if itemWorth(e.item) != e.worth || g.internalRemoveItem(e.item, -1) != enums.RET_NOERROR {
			return false
		}
		if e.worth > money {
			g.addMoney(d, e.worth-money, flags)
			return true
		}
		money -= e.worth
	}
	return money == 0
}

func positiveMoneyWorths(moneyMap map[int32]int32) []int32 {
	worths := make([]int32, 0, len(moneyMap))
	for worth := range moneyMap {
		if worth > 0 {
			worths = append(worths, worth)
		}
	}
	sort.Slice(worths, func(i, j int) bool { return worths[i] > worths[j] })
	return worths
}

func (g *Game) addMoney(d cyl, money int64, flags uint32) {
	mm := g.Items.MoneyMap()
	for _, w := range positiveMoneyWorths(mm) {
		tmp := money / int64(w)
		money -= tmp * int64(w)
		if tmp == 0 {
			continue
		}
		for {
			n := min(int64(100), tmp)
			remain := g.CreateItem(uint16(mm[w]), uint16(n))
			if remain != nil {
				var rem uint32
				var stack *Item
				if g.internalAddItem(d, remain, indexWhereever, flags, &rem, &stack) != enums.RET_NOERROR {
					if t := cylinderTile(d); t != nil {
						g.internalAddItem(cyl{t: t}, remain, indexWhereever, FLAG_NOLIMIT, &rem, &stack)
					}
				}
			}
			tmp -= n
			if tmp <= 0 {
				break
			}
		}
	}
}

// Neighbor coordinate offsets wrap at 16 bits.
func (g *Game) getClosestFreeTile(c *Creature, pos position.Position, extended, ignoreHouse bool) position.Position {
	rel := [][2]int{{0, 0}, {-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 1}, {1, -1}, {1, 0}, {1, 1}}
	if extended {
		rel = append(rel, [2]int{-2, 0}, [2]int{0, -2}, [2]int{0, 2}, [2]int{2, 0})
	}
	tail := append([][2]int(nil), rel[1:]...)
	for i, j := range g.shuffle(len(tail)) {
		rel[1+i] = tail[j]
	}
	for _, r := range rel {
		tile := g.Map.TileAt(position.Position{X: uint16(int(pos.X) + r[0]), Y: uint16(int(pos.Y) + r[1]), Z: pos.Z})
		if c.player != nil {
			p := c.player
			if tile == nil || tile.ground == nil {
				continue
			}
			ret := tile.queryAddCreature(&p.Creature, FLAG_IGNOREBLOCKITEM)
			if ret == enums.RET_NOTENOUGHROOM ||
				(ret == enums.RET_NOTPOSSIBLE && !p.HasCustomFlag(enums.PlayerCustomFlag_CanMoveAnywhere)) ||
				(ret == enums.RET_PLAYERISNOTINVITED && !ignoreHouse && !p.HasFlag(enums.PlayerFlag_CanEditHouses)) {
				continue
			}
			return tile.pos
		}
		if tile != nil && tile.queryAddCreature(c, FLAG_IGNOREBLOCKITEM) == enums.RET_NOERROR {
			return tile.pos
		}
	}
	return position.Position{}
}
