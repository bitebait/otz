// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

const raidCheckSeconds = 60
const raidChanceMax = 10_000_000

type raidRun struct {
	def     *datapack.Raid
	events  []datapack.RaidEvent
	index   int
	refs    uint32
	timer   dispatch.EventID
	retired bool
}

type raidState struct {
	list        []*raidRun
	running     *raidRun
	timer       dispatch.EventID
	lastEnd     uint64
	generation  uint64
	indexLoaded bool
	started     bool
}

// RaidBufferScripts is the optional script port for registered inline raid events.
type RaidBufferScripts interface {
	RunRegisteredRaidBuffer(raid *datapack.Raid, index int, source string) bool
	RetainRaidBuffers(catalog *datapack.Raids)
}

// Retain active runs for unchanged raids on reload.
func (g *Game) SetRaids(catalog *datapack.Raids) {
	g.assertOnQueue("SetRaids")
	state := &g.raidState
	existing := make(map[*datapack.Raid][]*raidRun, len(state.list))
	for _, r := range state.list {
		existing[r.def] = append(existing[r.def], r)
	}
	var next []*raidRun
	for _, def := range catalog.All() {
		if runs := existing[def]; len(runs) != 0 {
			next = append(next, runs[0])
			existing[def] = runs[1:]
		} else {
			next = append(next, &raidRun{def: def, events: def.Events()})
		}
	}
	for _, r := range state.list {
		if lost := existing[r.def]; len(lost) != 0 && lost[0] == r {
			existing[r.def] = lost[1:]
			g.retireRaid(r)
		}
	}
	state.list = next
	if scripts, ok := g.Scripts.(RaidBufferScripts); ok {
		scripts.RetainRaidBuffers(catalog)
	}
}

// SetRaidsIndexLoaded gates periodic startup on loading the main index.
func (g *Game) SetRaidsIndexLoaded(loaded bool) {
	g.assertOnQueue("SetRaidsIndexLoaded")
	g.raidState.indexLoaded = loaded
}

func (g *Game) retireRaid(r *raidRun) {
	r.retired = true
	g.stopEvent(r.timer)
	r.timer = 0
	if g.raidState.running == r {
		g.raidState.running = nil
	}
	r.def, r.events = nil, nil
}

func (g *Game) clearRaids() {
	g.releaseRaids()
	if g.Scripts != nil {
		g.Scripts.ResetRaidVM()
	}
}

func (g *Game) releaseRaids() {
	state := &g.raidState
	for _, r := range state.list {
		g.retireRaid(r)
	}
	g.stopEvent(state.timer)
	*state = raidState{generation: state.generation + 1}
}

func (g *Game) startRaids() bool {
	state := &g.raidState
	if !state.indexLoaded || state.started {
		return false
	}
	state.started, state.lastEnd = true, uint64(g.now())
	g.scheduleRaidCheck()
	return true
}

func (g *Game) scheduleRaidCheck() {
	state := &g.raidState
	generation := state.generation
	state.timer = g.addEvent(raidCheckSeconds*time.Second, func() {
		if g.raidState.generation == generation {
			g.checkRaids()
		}
	})
}

func (g *Game) checkRaids() {
	state := &g.raidState
	g.scheduleRaidCheck()
	if state.running != nil {
		return
	}
	now := uint64(g.now())
	for _, r := range state.list {
		// The interval is in seconds and the margin is in milliseconds. The comparison is strict.
		interval := r.def.Interval()
		if !r.def.Enabled() || r.refs != 0 || now <= state.lastEnd+r.def.Margin() || interval == 0 {
			continue
		}
		if raidChanceMax*raidCheckSeconds/interval >= uint32(g.monsterRoll(0, raidChanceMax)) && g.startRaid(r) {
			return
		}
	}
}

// ExecuteRaid attempts to start a named raid and reports an unknown raid only when none is running.
func (g *Game) ExecuteRaid(name string) (started, missing bool) {
	g.assertOnQueue("ExecuteRaid")
	state := &g.raidState
	if state.running != nil {
		return false, false
	}
	for _, r := range state.list {
		if tools.ToLower(r.def.Name()) == tools.ToLower(name) {
			return g.startRaid(r), false
		}
	}
	return false, true
}

func (g *Game) startRaid(r *raidRun) bool {
	if r.refs != 0 {
		return true
	}
	if r.index >= len(r.events) {
		return false
	}
	g.raidState.running = r
	g.scheduleRaidEvent(r, r.events[r.index].Base().Delay)
	return true
}

func (g *Game) scheduleRaidEvent(r *raidRun, delay uint32) {
	event := r.events[r.index]
	r.index++
	r.timer = g.addEvent(time.Duration(delay)*time.Millisecond, func() {
		if r.retired {
			return
		}
		if !g.executeRaidEvent(r, event) || r.retired || r.index >= len(r.events) {
			if r.retired {
				return
			}
			g.resetRaid(r)
			return
		}
		delay := max(int32(datapack.RaidMinTicks), int32(r.events[r.index].Base().Delay-event.Base().Delay))
		g.scheduleRaidEvent(r, uint32(delay))
	})
}

func (g *Game) resetRaid(r *raidRun) {
	g.stopEvent(r.timer)
	r.timer = 0
	if r.retired {
		return
	}
	if r.refs != 0 && r.def.RefType() == datapack.RaidRefBlock {
		return
	}
	if r.refs == 0 || r.def.RefType() != datapack.RaidRefSingle {
		r.index = 0
	}
	if g.raidState.running == r {
		g.raidState.running = nil
		g.raidState.lastEnd = uint64(g.now())
	}
}

func (g *Game) releaseRaidRef(r *raidRun) {
	if r == nil || r.retired || r.refs == 0 {
		return
	}
	r.refs--
	if r.refs == 0 && r.timer == 0 {
		g.resetRaid(r)
	}
}

func (g *Game) releaseItemRaidRef(it *Item) {
	if run := it.raidRun(); run != nil {
		it.ext.raid = nil
		g.releaseRaidRef(run)
	}
}

func (g *Game) executeRaidEvent(r *raidRun, event datapack.RaidEvent) bool {
	ref := r.def.UsesRef() && event.Base().Ref
	refMonster := func(c *Creature) {
		if ref && !c.removed && !r.retired {
			r.refs++
			c.monster.raid = r
		}
	}
	switch e := event.(type) {
	case datapack.RaidAnnounceEvent:
		return g.broadcastMessage(e.Message, e.MessageType)
	case datapack.RaidEffectEvent:
		g.addMagicEffect(e.Position, uint8(e.Effect))
		return true
	case datapack.RaidItemSpawnEvent:
		return g.raidSpawnItem(r, e, ref)
	case datapack.RaidSingleSpawnEvent:
		c, result := g.createMonster(e.MonsterName, e.Position, false, true, false)
		switch result {
		case MonsterPlaced:
			refMonster(c)
			return true
		case MonsterTypeMissing:
			g.warn("[Error - SingleSpawnEvent::executeEvent] Cannot create monster " + e.MonsterName)
		default:
			g.warn("[Error - SingleSpawnEvent::executeEvent] Cannot spawn monster " + e.MonsterName)
		}
		return false
	case datapack.RaidAreaSpawnEvent:
		pick := func(lo, hi uint16) uint16 { return uint16(g.monsterRoll(int32(lo), int32(hi))) }
		for _, spec := range e.Monsters() {
			amount := uint32(g.monsterRoll(int32(spec.Min), int32(spec.Max)))
			for i := uint32(0); i < amount; i++ {
				t := g.monsterType(spec.Name)
				if t == nil {
					g.warn("[Error - AreaSpawnEvent::executeEvent] Cannot create monster " + spec.Name)
					return false
				}
				c := g.newMonster(t)
				placed := false
				for attempt := 0; attempt < 10; attempt++ {
					pos := position.New(pick(e.From.X, e.To.X), pick(e.From.Y, e.To.Y), pick(e.From.Z, e.To.Z))
					if g.placeCreatureExtended(c, pos, true, false) {
						refMonster(c)
						placed = true
						break
					}
				}
				if !placed {
					g.releaseAutoID(c)
				}
			}
		}
		return true
	case datapack.RaidScriptEvent:
		if e.File != "" {
			scripts, ok := g.Scripts.(interface{ RunRaidScriptFile(string) bool })
			return ok && scripts.RunRaidScriptFile(e.File)
		}
		if scripts, ok := g.Scripts.(RaidBufferScripts); ok && r.def != nil && r.index > 0 {
			return scripts.RunRegisteredRaidBuffer(r.def, r.index-1, e.Buffer)
		}
		return g.Scripts != nil && g.Scripts.RunRaidScript(e.Buffer)
	}
	return false
}

func (g *Game) raidSpawnItem(r *raidRun, e datapack.RaidItemSpawnEvent, ref bool) bool {
	if uint32(g.monsterRoll(0, datapack.RaidMaxItemChance)) > e.Chance {
		return true
	}
	tile := g.Map.TileAt(e.Position)
	if tile == nil {
		g.warn(fmt.Sprintf("[Fatal - ItemSpawnEvent::executeEvent] Missing tile at position %s", e.Position))
		return false
	}
	e = e.ResolveItemID(g.Items)
	id, amount := uint16(e.ItemID), e.SubType
	stackable := g.Items.Get(int32(id)).Stackable
	for {
		n := amount
		if stackable && n > 100 {
			n = 100
		}
		item := g.CreateItem(id, uint16(n))
		var remainder uint32
		var stack *Item
		if item == nil || g.internalAddItem(cyl{t: tile}, item, indexWhereever, FLAG_NOLIMIT, &remainder, &stack) != enums.RET_NOERROR {
			g.warn(fmt.Sprintf("[Error - ItemSpawnEvent::executeEvent] Cannot spawn item with id %d", e.ItemID))
			return false
		}
		if ref && !item.IsRemoved() && !r.retired {
			r.refs++
			item.ensureExt().raid = r
		}
		if amount == n {
			return true
		}
		amount -= n
	}
}
