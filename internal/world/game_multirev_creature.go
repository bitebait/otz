// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// StorageEntry is a storage key and its unconverted string value.
type StorageEntry = persist.StorageEntry

// SteerCreature plans one step toward the destination.
// The third argument is reserved. r3884 uses the standard path search limit.
func (g *Game) SteerCreature(cid uint32, dest position.Position, _ uint16) bool {
	g.assertOnQueue("SteerCreature")
	c := g.CreatureByID(cid)
	if c == nil || c.tile == nil {
		return false
	}
	fpp := newFindPathParams()
	fpp.minTargetDist, fpp.maxTargetDist = 0, 1
	path, ok := g.getPathToEx(c, dest, fpp)
	if !ok {
		return false
	}
	if position.AreInRange3(1, 1, 0, c.Position(), dest) {
		return true
	}
	if p := c.player; p != nil && !p.cannotMove {
		// Step duration is in milliseconds. Walk completion posts a fresh path lookup.
		p.setNextWalkActionTask(&walkTask{
			delay: max(schedulerMinTicks, time.Duration(c.stepDuration())*time.Millisecond),
			fn:    func() { g.SteerCreature(cid, dest, 0) },
		})
	}
	c.startAutoWalk(path[:1])
	return true
}

// ChangePlayerName persists the new identity before updating live state.
func (g *Game) ChangePlayerName(pid uint32, newName string) bool {
	g.assertOnQueue("ChangePlayerName")
	p := g.PlayerByID(pid)
	if p == nil || p.IsAccountManager() {
		return false
	}
	return g.ChangePlayerNameByGUID(p.guid, p.name, newName)
}

// ChangePlayerNameByGUID also handles offline characters.
func (g *Game) ChangePlayerNameByGUID(guid uint32, oldName, newName string) bool {
	g.assertOnQueue("ChangePlayerNameByGUID")
	if guid == 0 || g.Directory == nil || newName == "" || cstr(newName) != newName {
		return false
	}
	if owner, _, exists := g.Directory.GetGUIDByName(newName, true); exists && owner != guid {
		return false
	}
	if !g.Directory.ChangeName(guid, newName, oldName) {
		return false
	}
	for _, online := range g.playerOrder {
		if online.guid != guid || online.IsRemoved() || online.IsAccountManager() {
			continue
		}
		online.nameDesc = newName + strings.TrimPrefix(online.nameDesc, online.name)
		online.name = newName
	}
	g.publishPlayers()
	if house := g.houseByPlayerID(guid); house != nil {
		house.updateDoorDescriptionWithOwner(newName)
	}
	return true
}

// CreatureStorageList returns a snapshot ordered by key, or nil for a missing creature.
func (g *Game) CreatureStorageList(cid uint32) []StorageEntry {
	g.assertOnQueue("CreatureStorageList")
	if c := g.CreatureByID(cid); c != nil {
		return c.storageEntries()
	}
	return nil
}

// GlobalStorageList snapshots the live Lua storage, including changes since the last save.
// GlobalStorageValues is an optional script hook read on the game queue.
func (g *Game) GlobalStorageList() []StorageEntry {
	g.assertOnQueue("GlobalStorageList")
	if holder, ok := g.Scripts.(interface {
		GlobalStorageValues() map[persist.StorageKey]string
	}); ok {
		return storageEntries(holder.GlobalStorageValues())
	}
	return nil
}

func storageEntries(values map[persist.StorageKey]string) []StorageEntry {
	entries := make([]StorageEntry, 0, len(values))
	for key, value := range values {
		entries = append(entries, StorageEntry{Key: key, Value: value})
	}
	slices.SortFunc(entries, func(a, b StorageEntry) int { return a.Key.Compare(b.Key) })
	return entries
}

func (c *Creature) storageEntries() []StorageEntry {
	entries := make([]StorageEntry, 0, len(c.storage)+len(c.textStorage))
	for _, key := range c.StorageKeys() {
		entries = append(entries, StorageEntry{Key: persist.NumericStorageKey(key), Value: c.storage[key]})
	}
	textStart := len(entries)
	for key, value := range c.textStorage {
		entries = append(entries, StorageEntry{Key: key, Value: value})
	}
	slices.SortFunc(entries[textStart:], func(a, b StorageEntry) int { return cmp.Compare(a.Key, b.Key) })
	return entries
}

// PlayerClientVersion returns the version supplied with the current player's login.
func (g *Game) PlayerClientVersion(pid uint32) uint16 {
	g.assertOnQueue("PlayerClientVersion")
	if p := g.PlayerByID(pid); p != nil {
		return p.version
	}
	return 0
}

// PlayerOperatingSystem returns the uint16 OS supplied with the current player's login.
func (g *Game) PlayerOperatingSystem(pid uint32) uint16 {
	g.assertOnQueue("PlayerOperatingSystem")
	if p := g.PlayerByID(pid); p != nil {
		return uint16(p.OperatingSystem()) // LoginRequest.OS comes from the uint16 game handshake.
	}
	return 0
}

// ExistMonsterByName reports whether the named monster type exists.
func (g *Game) ExistMonsterByName(name string) bool {
	g.assertOnQueue("ExistMonsterByName")
	_, ok := g.MonsterType(name)
	return ok
}
