// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/world"
)

// ChannelList returns the channel definitions exposed to scripts.
func (h host) ChannelList() []script.MultiRevChannel {
	if h.s.Game == nil {
		return nil
	}
	channels := h.s.Game.ChannelList()
	out := make([]script.MultiRevChannel, len(channels))
	for i, channel := range channels {
		out[i] = script.MultiRevChannel{
			ID: channel.ID, Name: channel.Name, Flags: channel.Flags,
			Level: channel.Level, Access: channel.Access,
		}
	}
	return out
}

// CreatureChannelSay sends channel speech to the specified recipient.
func (h host) CreatureChannelSay(target, speaker uint32, text string, speakType uint8, channelID uint16) bool {
	return h.s.Game.CreatureChannelSay(target, speaker, text, speakType, channelID)
}

// OpenChannel opens the selected channel for the named player ID.
func (h host) OpenChannel(pid uint32, channelID uint16) bool {
	return h.s.Game.OpenChannel(pid, channelID)
}

// GroupIDs returns the IDs defined in the group catalog.
func (h host) GroupIDs() []uint32 {
	if h.s.Game == nil || h.s.Game.Groups == nil {
		return nil
	}
	return h.s.Game.Groups.IDs()
}

// ChangePlayerName updates the stored name and reconciles online state.
func (h host) ChangePlayerName(guid uint32, oldName, newName string) bool {
	return h.s.Game.ChangePlayerNameByGUID(guid, oldName, newName)
}

// CreatureStorageList returns the storage entries for a loaded creature.
func (h host) CreatureStorageList(cid uint32) []persist.StorageEntry {
	return h.s.Game.CreatureStorageList(cid)
}

var (
	_ script.CreatureStorage = hCreature{}
	_ interface {
		GlobalStorageValues() map[persist.StorageKey]string
	} = (*scriptHooks)(nil)
	_ interface {
		SnapshotGlobalStorage() (map[persist.StorageKey]string, bool)
	} = (*scriptHooks)(nil)
)

// GlobalStorageList returns the shared world storage entries.
func (h host) GlobalStorageList() []persist.StorageEntry {
	return h.s.Game.GlobalStorageList()
}

// PlayerClientVersion returns the client version recorded for the connected player.
func (h host) PlayerClientVersion(pid uint32) uint16 {
	return h.s.Game.PlayerClientVersion(pid)
}

// PlayerOperatingSystem returns the platform identifier reported by the player's client.
func (h host) PlayerOperatingSystem(pid uint32) uint16 {
	return h.s.Game.PlayerOperatingSystem(pid)
}

// SteerCreature starts movement toward the destination with the supplied path search limit.
func (h host) SteerCreature(cid uint32, dest position.Position, maxNodes uint16) bool {
	return h.s.Game.SteerCreature(cid, dest, maxNodes)
}

// ExistMonsterByName reports whether the monster catalog contains the name.
func (h host) ExistMonsterByName(name string) bool {
	return h.s.Game.ExistMonsterByName(name)
}

// IsItemDoor reports whether the item type is cataloged as a door.
func (h host) IsItemDoor(itemID uint16) bool {
	return h.s.Game.IsItemDoor(itemID)
}

// ContainerItems enumerates the items held directly inside an item container.
func (h host) ContainerItems(container *world.Item) ([]*world.Item, bool) {
	return h.s.Game.ContainerItems(container)
}
