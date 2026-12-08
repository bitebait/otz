// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"fmt"

	"github.com/bitebait/otz/internal/position"
)

// The hotkey sentinel lets the server resolve the item by sprite.
var HotkeyPos = position.Position{X: 0xFFFF}

// Inventory positions encode the slot in Y.
func InventoryPos(slot int) position.Position {
	return position.Position{X: 0xFFFF, Y: uint16(slot)}
}

// Container positions set bit 0x40 in Y and put the item index in Z.
func ContainerPos(cid, index int) position.Position {
	return position.Position{X: 0xFFFF, Y: 0x40 + uint16(cid), Z: uint16(index)}
}

func putPos(b []byte, p position.Position) []byte {
	return append(b, byte(p.X), byte(p.X>>8), byte(p.Y), byte(p.Y>>8), byte(p.Z))
}

func putU16(b []byte, v uint16) []byte { return append(b, byte(v), byte(v>>8)) }

func useItemPacket(pos position.Position, sprite uint16, stack int8, index uint8) []byte {
	b := putPos([]byte{0x82}, pos)
	b = putU16(b, sprite)
	return append(b, byte(stack), index)
}

func useItemExPacket(from position.Position, fromSprite uint16, fromStack int8,
	to position.Position, toSprite uint16, toStack int8) []byte {
	b := putPos([]byte{0x83}, from)
	b = putU16(b, fromSprite)
	b = append(b, byte(fromStack))
	b = putPos(b, to)
	b = putU16(b, toSprite)
	return append(b, byte(toStack))
}

func battleWindowPacket(from position.Position, sprite uint16, fromStack int8, creatureID uint32) []byte {
	b := putPos([]byte{0x84}, from)
	b = putU16(b, sprite)
	b = append(b, byte(fromStack))
	return append(b, byte(creatureID), byte(creatureID>>8), byte(creatureID>>16), byte(creatureID>>24))
}

// UseItem encodes stack -1 as 255 and index as u8.
func (g *Game) UseItem(pos position.Position, sprite uint16, stack int8, index uint8) error {
	return g.Raw(useItemPacket(pos, sprite, stack, index)...)
}

// UseItemEx sends the 0x83 use-with request.
func (g *Game) UseItemEx(from position.Position, fromSprite uint16, fromStack int8,
	to position.Position, toSprite uint16, toStack int8) error {
	return g.Raw(useItemExPacket(from, fromSprite, fromStack, to, toSprite, toStack)...)
}

// UseBattleWindow sends the 0x84 use-on-creature request.
func (g *Game) UseBattleWindow(from position.Position, sprite uint16, fromStack int8, creatureID uint32) error {
	return g.Raw(battleWindowPacket(from, sprite, fromStack, creatureID)...)
}

// FindItem returns the stack index of a client id on a tile.
func (v *View) FindItem(pos position.Position, clientID uint16) (stack int8, ok bool) {
	for i, t := range v.Tiles[pos] {
		if t.Item != nil && t.Item.ClientID == clientID && i < 128 {
			return int8(i), true
		}
	}
	return 0, false
}

func throwPacket(from position.Position, sprite uint16, stack int8, to position.Position, count uint8) []byte {
	b := putPos([]byte{0x78}, from)
	b = putU16(b, sprite)
	b = append(b, byte(stack))
	b = putPos(b, to)
	return append(b, count)
}

// Throw sends the 0x78 move-item request.
func (g *Game) Throw(from position.Position, sprite uint16, stack int8, to position.Position, count uint8) error {
	return g.Raw(throwPacket(from, sprite, stack, to, count)...)
}

// ThrowFromTile moves an item found on a tile.
func (g *Game) ThrowFromTile(pos position.Position, clientID uint16, to position.Position, count uint8) error {
	stack, ok := g.V.FindItem(pos, clientID)
	if !ok {
		return fmt.Errorf("testclient: item %d is not on tile %v", clientID, pos)
	}
	return g.Throw(pos, clientID, stack, to, count)
}

// Inventory moves use stack position zero.
func (g *Game) ThrowFromSlot(slot int, to position.Position, count uint8) error {
	if slot < 0 || slot >= len(g.V.Inventory) || g.V.Inventory[slot] == nil {
		return fmt.Errorf("testclient: slot %d is empty", slot)
	}
	return g.Throw(InventoryPos(slot), g.V.Inventory[slot].ClientID, 0, to, count)
}

// Container moves use the item index as the stack position.
func (g *Game) ThrowFromContainer(cid, index int, to position.Position, count uint8) error {
	c := g.V.Containers[uint8(cid)]
	if c == nil || index < 0 || index >= len(c.Items) {
		return fmt.Errorf("testclient: window %d does not hold item %d", cid, index)
	}
	return g.Throw(ContainerPos(cid, index), c.Items[index].ClientID, int8(index), to, count)
}

// UseAt uses an item found on a tile in one container window.
func (g *Game) UseAt(pos position.Position, clientID uint16, window uint8) error {
	stack, ok := g.V.FindItem(pos, clientID)
	if !ok {
		return fmt.Errorf("testclient: item %d is not on tile %v", clientID, pos)
	}
	return g.UseItem(pos, clientID, stack, window)
}
