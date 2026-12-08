// SPDX-License-Identifier: GPL-3.0-or-later

package world

// LifecycleState is safe to read before Queue.Run or after it has returned.
type LifecycleState struct {
	SpawnsLoaded   bool
	SpawnsStarted  bool
	SpawnGroups    int
	LinkedMonsters int
	Raids          int
	RaidRunning    bool
	RaidTimer      bool
	RaidStarted    bool
}

// LifecycleState returns the published lifecycle state for readers outside the game queue.
func (g *Game) LifecycleState() LifecycleState {
	state := LifecycleState{
		SpawnsLoaded:  g.Spawns != nil,
		SpawnsStarted: g.spawnsStarted,
		SpawnGroups:   len(g.spawnGroups),
		Raids:         len(g.raidState.list),
		RaidRunning:   g.raidState.running != nil,
		RaidTimer:     g.raidState.timer != 0,
		RaidStarted:   g.raidState.started,
	}
	for _, c := range g.creatures {
		if c.monster != nil && c.monster.spawn != nil {
			state.LinkedMonsters++
		}
	}
	return state
}

// Release map references only after the game queue has stopped.
func (g *Game) ReleaseSpawnsAndRaids() {
	g.releaseSpawns()
	g.releaseRaids()
}

// RaidLink links a spawned entity to its raid.
type RaidLink struct {
	Linked          bool
	HoldsDefinition bool
	Events          int
}

func raidLink(r *raidRun) RaidLink {
	if r == nil {
		return RaidLink{}
	}
	return RaidLink{Linked: true, HoldsDefinition: r.def != nil, Events: len(r.events)}
}

// RaidLink returns the raid link held by the item.
func (it *Item) RaidLink() RaidLink { return raidLink(it.raidRun()) }

// RaidLink returns the raid link held by the creature.
func (c *Creature) RaidLink() RaidLink {
	if c.monster == nil {
		return RaidLink{}
	}
	return raidLink(c.monster.raid)
}
