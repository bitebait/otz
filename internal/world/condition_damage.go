// SPDX-License-Identifier: GPL-3.0-or-later

// The think loop advances condition damage every 500 ms.

package world

import (
	"math"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

// The damage specification is immutable. Clone it before changing a copy.
type DamageSpec struct {
	List                                  []items.DamageInterval
	savedList                             []damageEntry // Persisted interval with remaining time.
	Period, TickInterval, Min, Max, Start int32
	ZeroTickInterval                      bool // Distinguishes an explicit zero from the default.
}

// Clone copies the damage condition specification for independent use.
func (d *DamageSpec) Clone() *DamageSpec {
	if d == nil {
		return nil
	}
	c := *d
	c.List = append([]items.DamageInterval(nil), d.List...)
	c.savedList = append([]damageEntry(nil), d.savedList...)
	return &c
}

type damageEntry struct{ interval, timeLeft, value int32 }

type damageState struct {
	list                             []damageEntry
	period, periodTick, tickInterval int32
	min, max, start                  int32
	delayed, forceUpdate             bool
	owner                            uint32
}

const defaultDamageTickInterval = 2000 // Default damage period in milliseconds.

func isDamageCondition(kind uint32) bool {
	switch int32(kind) {
	case enums.ConditionFire, enums.ConditionEnergy, enums.ConditionPoison, enums.ConditionFreezing,
		enums.ConditionDazzled, enums.ConditionCursed, enums.ConditionDrown, enums.ConditionPhysical:
		return true
	}
	return false
}

func newDamageState(spec *ConditionSpec) *damageState {
	d := &damageState{tickInterval: defaultDamageTickInterval, owner: spec.Owner, delayed: spec.Delayed, forceUpdate: spec.ForceUpdate}
	if ds := spec.Damage; ds != nil {
		d.list = append(d.list, ds.savedList...)
		for _, e := range ds.List {
			d.list = append(d.list, damageEntry{interval: e.Interval, timeLeft: e.Interval, value: e.Value})
		}
		d.period, d.min, d.max, d.start = ds.Period, ds.Min, ds.Max, ds.Start
		if ds.TickInterval != 0 || ds.ZeroTickInterval {
			d.tickInterval = ds.TickInterval
		}
	}
	return d
}

func (d *damageState) totalTicks() int32 {
	var sum int32
	for _, e := range d.list {
		sum += e.interval
	}
	return sum
}

// ConditionToDamageType maps a damage condition to its combat damage type.
func ConditionToDamageType(kind uint32) enums.CombatType {
	switch int32(kind) {
	case enums.ConditionFire:
		return enums.COMBAT_FIREDAMAGE
	case enums.ConditionEnergy:
		return enums.COMBAT_ENERGYDAMAGE
	case enums.ConditionPoison:
		return enums.COMBAT_EARTHDAMAGE
	case enums.ConditionFreezing:
		return enums.COMBAT_ICEDAMAGE
	case enums.ConditionDazzled:
		return enums.COMBAT_HOLYDAMAGE
	case enums.ConditionCursed:
		return enums.COMBAT_DEATHDAMAGE
	case enums.ConditionDrown:
		return enums.COMBAT_DROWNDAMAGE
	case enums.ConditionPhysical:
		return enums.COMBAT_PHYSICALDAMAGE
	}
	return enums.COMBAT_NONE
}

// DamageToConditionType omits drowning, drains and healing, as the original does.
func DamageToConditionType(kind enums.CombatType) uint32 {
	switch kind {
	case enums.COMBAT_FIREDAMAGE:
		return uint32(enums.ConditionFire)
	case enums.COMBAT_ENERGYDAMAGE:
		return uint32(enums.ConditionEnergy)
	case enums.COMBAT_EARTHDAMAGE:
		return uint32(enums.ConditionPoison)
	case enums.COMBAT_ICEDAMAGE:
		return uint32(enums.ConditionFreezing)
	case enums.COMBAT_HOLYDAMAGE:
		return uint32(enums.ConditionDazzled)
	case enums.COMBAT_DEATHDAMAGE:
		return uint32(enums.ConditionCursed)
	case enums.COMBAT_PHYSICALDAMAGE:
		return uint32(enums.ConditionPhysical)
	}
	return uint32(enums.ConditionNone)
}

func (c *Creature) addDamage(a *activeCondition, rounds, time, value int32) bool {
	d := a.dmg
	if rounds == -1 {
		d.tickInterval = abs32(time)
		a.Ticks = -1
		d.period = value
		return true
	}
	if d.period > 0 {
		return false
	}
	for i := int32(0); i < rounds; i++ {
		d.list = append(d.list, damageEntry{interval: time, timeLeft: time, value: value})
		if a.Ticks != -1 {
			a.setTicks(c.g.now(), a.Ticks+time)
		}
	}
	return true
}

func (a *activeCondition) setTicks(now int64, t int32) {
	a.Ticks = t
	if t > 0 { // Nonpositive ticks leave the stored end time unchanged.
		a.end = now + int64(t)
	}
}

func (c *Creature) initDamage(a *activeCondition) bool {
	d := a.dmg
	if d.period != 0 || len(d.list) > 0 {
		return true
	}
	a.setTicks(c.g.now(), 0)
	amount := c.g.roll(d.min, d.max, tools.DistroUniform)
	if amount == 0 {
		return false
	}
	if d.start > d.max {
		d.start = d.max
	} else if d.start == 0 {
		d.start = max(1, cppInt32(math.Ceil(float64(float32(amount))/20.0)))
	}
	for _, v := range items.GenerateDamageList(amount, d.start) {
		c.addDamage(a, 1, d.tickInterval, -v)
	}
	return len(d.list) > 0
}

// Unless delayed, try the first hit immediately and discard the condition on failure.
func (c *Creature) startDamage(a *activeCondition) bool {
	if a.Ticks > 0 {
		a.end = c.g.now() + int64(a.Ticks)
	}
	if !c.initDamage(a) {
		return false
	}
	if a.dmg.delayed {
		return true
	}
	damage, ok := a.nextDamage()
	return !ok || c.doConditionDamage(a, damage)
}

// Pop the first entry only for a finite condition.
func (a *activeCondition) nextDamage() (int32, bool) {
	d := a.dmg
	if d.period != 0 {
		return d.period, true
	}
	if len(d.list) == 0 {
		return 0, false
	}
	v := d.list[0].value
	if a.Ticks != -1 {
		d.list = d.list[1:]
	}
	return v, true
}

// Resolve the current owner on each unsuppressed tick. Condition damage skips PvP halving.
func (c *Creature) doConditionDamage(a *activeCondition, damage int32) bool {
	if c.conditionSuppressions&a.Type != 0 {
		return true
	}
	ct := ConditionToDamageType(a.Type)
	var attacker *Creature
	if a.dmg.owner != 0 {
		if o := c.g.CreatureByID(a.dmg.owner); o != nil && !o.IsRemoved() {
			attacker = o
		}
	}
	if c.g.combatBlockHit(ct, attacker, c, &damage, false, false) {
		return false
	}
	return c.g.combatChangeHealth(ct, attacker, c, damage, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
}

func (c *Creature) executeDamage(a *activeCondition, interval int32) bool {
	d := a.dmg
	if d.period != 0 {
		d.periodTick += interval
		if d.periodTick >= d.tickInterval {
			d.periodTick = 0
			c.doConditionDamage(a, d.period)
		}
	} else if len(d.list) > 0 {
		remove := a.Ticks != -1
		c.onTickCondition(a.Type, &remove)
		e := &d.list[0]
		e.timeLeft -= interval
		if e.timeLeft <= 0 {
			damage := e.value
			if remove {
				d.list = d.list[1:]
			} else {
				e.timeLeft = e.interval
			}
			c.doConditionDamage(a, damage)
		}
		if !remove {
			if a.Ticks > 0 {
				a.end += int64(interval)
			}
			interval = 0
		}
	}
	if a.Ticks == -1 {
		return true
	}
	a.Ticks = int32(max(0, int64(a.Ticks)-int64(interval)))
	now := c.g.now()
	if a.end >= now {
		return true
	}
	if !d.delayed || d.period != 0 || interval <= 0 || a.Ticks == 0 || len(d.list) == 0 {
		return false
	}
	// Expiry follows the clock, while each damage step represents 500 ms.
	// Compensate for queue delay while the logical duration still covers all hits.
	remaining := int64(d.list[0].timeLeft)
	for _, entry := range d.list[1:] {
		remaining += int64(entry.interval)
	}
	if remaining > int64(a.Ticks) {
		return false
	}
	a.setTicks(now, a.Ticks)
	return true
}

// A field matching the damage type keeps the condition on the creature.
func (c *Creature) onTickCondition(kind uint32, remove *bool) {
	if c.tile == nil {
		return
	}
	field := c.tile.FieldItem()
	if field == nil {
		return
	}
	switch int32(kind) {
	case enums.ConditionFire:
		*remove = field.Type().CombatType != enums.COMBAT_FIREDAMAGE
	case enums.ConditionEnergy:
		*remove = field.Type().CombatType != enums.COMBAT_ENERGYDAMAGE
	case enums.ConditionPoison:
		*remove = field.Type().CombatType != enums.COMBAT_EARTHDAMAGE
	case enums.ConditionDrown:
		*remove = field.Type().CombatType != enums.COMBAT_DROWNDAMAGE
	}
}

func (a *activeCondition) totalDamage() int32 {
	d := a.dmg
	var result int32
	if len(d.list) > 0 {
		for _, e := range d.list {
			result += e.value
		}
	} else {
		result = d.max + (d.max-d.min)/2
	}
	return abs32(result)
}

func (a *activeCondition) updateDamage(add *activeCondition) bool {
	if add.dmg.forceUpdate {
		return true
	}
	if a.Ticks == -1 && add.Ticks > 0 {
		return false
	}
	if add.Ticks <= a.Ticks {
		return false
	}
	if add.totalDamage() < a.totalDamage() {
		return false
	}
	if add.dmg.period < a.dmg.period {
		return false
	}
	return true
}

// A merge keeps the remaining time on the front entry and immediately applies undelayed damage.
func (c *Creature) mergeDamage(old, add *activeCondition) {
	if !old.updateDamage(add) {
		return
	}
	old.setTicks(c.g.now(), add.Ticks)
	o, n := old.dmg, add.dmg
	o.owner, o.max, o.min, o.start, o.tickInterval, o.period = n.owner, n.max, n.min, n.start, n.tickInterval, n.period
	nextTimeLeft := o.tickInterval
	if len(o.list) > 0 {
		nextTimeLeft = o.list[0].timeLeft
	}
	o.list = append([]damageEntry(nil), n.list...)
	if !c.initDamage(old) {
		return
	}
	if len(o.list) > 0 {
		o.list[0].timeLeft = nextTimeLeft
	}
	if !o.delayed {
		if damage, ok := old.nextDamage(); ok {
			c.doConditionDamage(old, damage)
		}
	}
}

func damageIcon(kind uint32) int32 {
	switch int32(kind) {
	case enums.ConditionFire:
		return 1 << 1
	case enums.ConditionEnergy:
		return 1 << 2
	case enums.ConditionPoison:
		return 1 << 0
	case enums.ConditionFreezing:
		return 1 << 9
	case enums.ConditionDazzled:
		return 1 << 10
	case enums.ConditionCursed:
		return 1 << 11
	case enums.ConditionDrown:
		return 1 << 8
	}
	return 0
}
