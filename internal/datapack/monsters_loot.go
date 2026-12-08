// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import "github.com/bitebait/otz/internal/tools"

// loadLoot preserves legacy lookup and narrowing: each names entry queries the full string and item IDs are stored as uint16.

func (l *monsterLoader) loadLoot(node *tools.XMLNode, b *MonsterLoot) bool {
	b.SubType, b.ActionID, b.UniqueID = -1, -1, -1

	if v, ok := monsterStrEither(node, "id", "ids"); ok {
		for _, id := range tools.ParseIntegerVec(v) {
			b.IDs = append(b.IDs, uint16(id))
			if l.cat.Get(id).IsContainer() {
				l.loadChildLoot(node, b)
			}
		}
	} else if v, ok := monsterStrEither(node, "name", "names"); ok {
		for range tools.ExplodeString(v, ";") {
			tmp := uint16(l.cat.IDByName(v))
			if tmp == 0 {
				continue
			}

			b.IDs = append(b.IDs, tmp)
			if l.cat.Get(int32(tmp)).IsContainer() {
				l.loadChildLoot(node, b)
			}
		}
	}

	if len(b.IDs) == 0 {
		return false
	}

	if v, ok := monsterIntEither(node, "count", "countmax"); ok {
		b.Count = uint16(max(1, min(100, v)))
	} else {
		b.Count = 1
	}

	if v, ok := monsterIntEither(node, "chance", "chance1"); ok {
		b.Chance = uint32(min(int32(MonsterMaxLootChance), v))
	} else {
		b.Chance = MonsterMaxLootChance
	}

	if v, ok := monsterIntEither(node, "subtype", "subType"); ok {
		b.SubType = v
	}

	if v, ok := monsterIntEither(node, "actionId", "actionid"); ok {
		b.ActionID = v
	} else if v, ok := node.ReadInteger("aid"); ok {
		b.ActionID = v
	}

	if v, ok := monsterIntEither(node, "uniqueId", "uniqueid"); ok {
		b.UniqueID = v
	} else if v, ok := node.ReadInteger("uid"); ok {
		b.UniqueID = v
	}

	if v, ok := node.ReadString("text"); ok {
		b.Text = v
	}

	return true
}

func (l *monsterLoader) loadChildLoot(node *tools.XMLNode, parent *MonsterLoot) {
	for _, p := range node.Children {
		if p.NameIs("inside") {
			for _, inside := range p.Children {
				var child MonsterLoot
				if l.loadLoot(inside, &child) {
					parent.Children = append(parent.Children, child)
				}
			}
			continue
		}

		var child MonsterLoot
		if l.loadLoot(p, &child) {
			parent.Children = append(parent.Children, child)
		}
	}
}

func monsterStrEither(n *tools.XMLNode, a, b string) (string, bool) {
	if v, ok := n.ReadString(a); ok {
		return v, true
	}
	return n.ReadString(b)
}
