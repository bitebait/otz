// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/enums"
)

// ContainerItems returns a copy of the container's immediate children in slot order.
func (g *Game) ContainerItems(container *Item) ([]*Item, bool) {
	g.assertOnQueue("ContainerItems")
	if container == nil || !container.IsContainer() || container.IsRemoved() {
		return nil, false
	}
	return slices.Clone(container.Contents()), true
}

// IsItemDoor tests the server item type (ITEM_TYPE_DOOR).
func (g *Game) IsItemDoor(itemID uint16) bool {
	g.assertOnQueue("IsItemDoor")
	return g.Items != nil && g.Items.Get(int32(itemID)).IsDoor()
}

// CreatureChannelSay sends a channel statement to the player and their cast viewers.
func (g *Game) CreatureChannelSay(targetPlayerID, speakerCreatureID uint32, text string, speakType uint8, channelID uint16) bool {
	g.assertOnQueue("CreatureChannelSay")
	target := g.livePlayer(targetPlayerID)
	speaker := g.CreatureByID(speakerCreatureID)
	if target == nil || speaker == nil {
		return false
	}
	target.SendToChannel(speaker, enums.SpeakClasses(speakType), text, channelID, 0)
	return true
}
