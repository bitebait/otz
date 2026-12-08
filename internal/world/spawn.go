// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"

	"github.com/bitebait/otz/internal/position"
)

type spawnSlot struct {
	datapack.ResolvedSpawnBlock
	creature *Creature
	last     int64
}

type spawnGroup struct {
	source   *datapack.Spawn
	radius   int32
	interval uint32
	slots    []spawnSlot
	event    dispatch.EventID
	retired  bool
}

// SetSpawns publishes the parsed spawn registry during boot or a mod reload.
func (g *Game) SetSpawns(spawns *datapack.Spawns) {
	g.assertOnQueue("SetSpawns")
	g.Spawns = spawns
	if !g.spawnsStarted {
		return
	}
	// Only groups whose definitions were replaced lose their timer and live links.
	existing := make(map[*datapack.Spawn][]*spawnGroup, len(g.spawnGroups))
	for _, group := range g.spawnGroups {
		existing[group.source] = append(existing[group.source], group)
	}
	var groups []*spawnGroup
	if spawns != nil {
		for _, source := range spawns.List {
			if old := existing[source]; len(old) != 0 {
				groups = append(groups, old[0])
				existing[source] = old[1:]
			} else {
				group := g.resolveSpawn(source)
				groups = append(groups, group)
				g.scheduleVacantSpawn(group)
			}
		}
	}
	// Walk the previous order also when cancelling several old groups.
	for _, old := range g.spawnGroups {
		if len(existing[old.source]) == 0 || existing[old.source][0] != old {
			continue
		}
		existing[old.source] = existing[old.source][1:]
		g.retireSpawn(old)
	}
	g.spawnGroups = groups
}

func (g *Game) retireSpawn(group *spawnGroup) {
	group.retired = true
	if group.event != 0 {
		g.stopEvent(group.event)
		group.event = 0
	}
	for i := range group.slots {
		if c := group.slots[i].creature; c != nil && c.monster.spawn == group {
			c.monster.spawn = nil
		}
	}
	group.slots = nil
}

func (g *Game) releaseSpawns() {
	for _, group := range g.spawnGroups {
		g.retireSpawn(group)
	}
	for _, c := range g.creatures {
		if c.monster != nil {
			c.monster.spawn = nil
		}
	}
	g.spawnGroups, g.spawnsStarted, g.Spawns = nil, false, nil
}

func (g *Game) resolveSpawn(source *datapack.Spawn) *spawnGroup {
	one := datapack.Spawns{List: []*datapack.Spawn{source}}
	rs, warnings := one.Resolve(func(p position.Position) bool { return g.Map.TileAt(p) != nil },
		func(name string) bool { return g.monsterType(name) != nil })
	for _, warning := range warnings {
		g.warn(warning.Msg)
	}
	group := &spawnGroup{source: source, radius: rs[0].Radius, interval: rs[0].IntervalMS}
	for _, block := range rs[0].Blocks {
		group.slots = append(group.slots, spawnSlot{ResolvedSpawnBlock: block})
	}
	return group
}

func (g *Game) startSpawns() {
	if g.spawnsStarted {
		return
	}
	g.spawnsStarted = true
	if g.Spawns == nil {
		return
	}
	for _, source := range g.Spawns.List {
		group := g.resolveSpawn(source)
		g.spawnGroups = append(g.spawnGroups, group)
		for i := range group.slots {
			g.placeSpawnSlot(group, &group.slots[i], true)
		}
		g.scheduleVacantSpawn(group)
	}
}

// placeSpawnSlot sets the spawn position, direction, and ownership only after placement succeeds.
func (g *Game) placeSpawnSlot(group *spawnGroup, slot *spawnSlot, startup bool) {
	c, _ := g.createMonster(slot.Name, slot.Pos, false, true, startup)
	if group.retired {
		return
	}
	slot.last = g.now()
	if c == nil || c.IsRemoved() {
		return
	}
	c.monster.spawn = group
	c.masterPos, c.masterRadius = slot.Pos, uint32(group.radius)
	c.direction = slot.Direction
	slot.creature = c
	// Startup spawns stay silent and off the creature check list until a spectator wakes them.
}

func (g *Game) scheduleSpawnCheck(group *spawnGroup) {
	if group.retired || group.event != 0 {
		return
	}
	group.event = g.addEvent(time.Duration(group.interval)*time.Millisecond, func() {
		if !group.retired {
			g.checkSpawn(group)
		}
	})
}

func (g *Game) checkSpawn(group *spawnGroup) {
	if group.retired {
		return
	}
	group.event = 0
	now := g.now()
	for i := range group.slots {
		slot := &group.slots[i]
		if slot.creature != nil && slot.creature.IsRemoved() {
			slot.creature.monster.spawn = nil
			slot.creature, slot.last = nil, now
		}
	}
	var attempts uint32
	for i := range group.slots {
		slot := &group.slots[i]
		if slot.creature != nil || now < slot.last+int64(slot.IntervalMS) {
			continue
		}
		var spectators []*Creature
		g.getSpectators(&spectators, slot.Pos, false, false, 0, 0, 0, 0)
		wait := false
		for _, c := range spectators {
			if c.player != nil && !c.player.HasFlag(enums.PlayerFlag_IgnoredByMonsters) {
				wait = true
				break
			}
		}
		if wait {
			slot.last = now
			continue
		}
		g.placeSpawnSlot(group, slot, false)
		if group.retired {
			return
		}
		attempts++
		if attempts >= uint32(g.cfgNum(config.RateSpawn)) {
			break
		}
	}
	g.scheduleVacantSpawn(group)
}

func (g *Game) scheduleVacantSpawn(group *spawnGroup) {
	for _, slot := range group.slots {
		if slot.creature == nil || slot.creature.IsRemoved() {
			g.scheduleSpawnCheck(group)
			return
		}
	}
}
