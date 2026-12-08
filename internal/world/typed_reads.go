// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/persist"
)

// The readers below separate a confirmed absence (found=false, err=nil) from a failed read.
// Stores without typed readers report absence for every miss, as before.

func (g *Game) readGuildOwner(guildID uint32) (owner uint32, found bool, err error) {
	if g.GuildRecords == nil {
		return 0, false, nil
	}
	if r, ok := g.GuildRecords.(persist.PlayerSnapshotReader); ok {
		return r.ReadGuildOwner(guildID)
	}
	owner, found = g.GuildRecords.SwapGuildIDToOwner(guildID)
	return owner, found, nil
}

func (g *Game) readNameByGUID(guid uint32) (name string, found bool, err error) {
	if g.Directory == nil {
		return "", false, nil
	}
	if r, ok := g.Directory.(persist.PlayerSnapshotReader); ok {
		return r.ReadNameByGUID(guid, false)
	}
	name, found = g.Directory.GetNameByGUID(guid, false)
	return name, found, nil
}

func (g *Game) readPlayer(name string) (rec persist.PlayerRecord, found bool, err error) {
	if orphan := g.orphanByName(name); orphan.epoch != 0 {
		return orphan.tp.Record, true, nil
	}
	return g.readStoredPlayer(name)
}

func (g *Game) readStoredPlayer(name string) (rec persist.PlayerRecord, found bool, err error) {
	if g.Players == nil {
		return rec, false, nil
	}
	if r, ok := g.Players.(persist.PlayerSnapshotReader); ok {
		return r.ReadPlayer(name, false)
	}
	rec, found = g.Players.LoadPlayer(name, false)
	return rec, found, nil
}

func (g *Game) orphanByName(name string) orphanRecord {
	for _, orphan := range g.saves.durable.orphans {
		if equalFoldASCII(orphan.name, name) {
			return orphan
		}
	}
	return orphanRecord{}
}

func (g *Game) offlinePlayer(name string, rec *persist.PlayerRecord, epoch uint64) *Player {
	if epoch != 0 {
		copy := *rec
		copy.Spells = slices.Clone(rec.Spells)
		rec = &copy
	}
	p := g.loadMailReceiver(name, rec)
	if epoch != 0 {
		d := &g.saves.durable
		if d.virtualEpoch == nil {
			d.virtualEpoch = make(map[*Player]uint64)
		}
		d.virtualEpoch[p] = epoch
	}
	return p
}

// lookupPlayerByGUID returns the online player or a virtual copy of the current record.
func (g *Game) lookupPlayerByGUID(guid uint32) (p *Player, virtual bool, err error) {
	if p = g.playerByGUID(guid); p != nil {
		return p, false, nil
	}
	if orphan, ok := g.saves.durable.orphans[guid]; ok {
		return g.offlinePlayer(orphan.name, &orphan.tp.Record, orphan.epoch), true, nil
	}
	if g.Directory == nil || g.Players == nil {
		return nil, false, nil
	}
	name, found, err := g.readNameByGUID(guid)
	if err != nil || !found {
		return nil, false, err
	}
	rec, found, err := g.readStoredPlayer(name)
	if err != nil || !found {
		return nil, false, err
	}
	return g.offlinePlayer(name, &rec, 0), true, nil
}
