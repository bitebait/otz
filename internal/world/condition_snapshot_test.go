// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func TestConditionUpdatesSkipEmptyList(t *testing.T) {
	reads := 0
	c := Creature{g: &Game{Now: func() int64 {
		reads++
		return 0
	}}}
	c.tickConditions(500)
	c.dispelConditions(conditionDrunk)
	if reads != 0 || len(c.conditions) != 0 {
		t.Errorf("empty list: clock reads = %d, conditions = %d, want 0 and 0", reads, len(c.conditions))
	}
}

func TestConditionTickSnapshotKeepsReplacement(t *testing.T) {
	for _, count := range []int{8, 12} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			g := worldBenchGame()
			tile := worldBenchTile(g, pos(100, 100, 7))
			c := worldBenchMonster(t, g, tile.pos)
			now := clockAt(g, 10_000)
			spec := ConditionSpec{Type: conditionFire, ID: enums.CONDITIONID_COMBAT, Delayed: true,
				Damage: &DamageSpec{List: []items.DamageInterval{{Interval: 500, Value: -10}}}}
			fire, _ := c.addCondition(spec)
			removed, _ := c.addCondition(ConditionSpec{Type: conditionLight, LightLevel: 2, Ticks: 10_000})
			var lights []*activeCondition
			for i := 1; i < count-1; i++ {
				light, _ := c.addCondition(ConditionSpec{Type: conditionLight, SubID: uint32(i), LightLevel: 2, Ticks: 10_000})
				lights = append(lights, light)
			}
			if len(c.conditions) != count {
				t.Fatalf("started with %d conditions, want %d", len(c.conditions), count)
			}
			var replacement *activeCondition
			g.Scripts = &conditionCombatHooks{statsChange: func(target *Creature) {
				g.RemoveCondition(target.id, conditionFire, 0)
				target.removeConditionInstance(removed)
				replacement, _ = target.addCondition(spec)
			}}
			*now += 501
			c.tickConditions(500)
			if replacement == nil || replacement == fire || replacement.Ticks != 500 ||
				removed.lightTicks != 0 || !slices.Equal(c.conditions, append(lights, replacement)) {
				t.Error("replacement must survive untouched and removed conditions must be skipped")
			}
			for _, light := range lights {
				if light.lightTicks != 500 {
					t.Errorf("light %d ticked for %d ms, want 500", light.SubID, light.lightTicks)
				}
			}
		})
	}
}

type conditionIconsClient struct {
	fakeClient
	onIcons func()
}

func (c *conditionIconsClient) SendIcons(int32) {
	if c.onIcons != nil {
		c.onIcons()
	}
}

func TestConditionDispelKeepsReplacement(t *testing.T) {
	for _, count := range []int{8, 12} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			g := NewGame(nil, nil)
			clockAt(g, 10_000)
			client := &conditionIconsClient{}
			p := g.newPlayer("Alice", client)
			p.conditions = make([]*activeCondition, 0, count)
			spec := ConditionSpec{Type: conditionDrunk, Ticks: -1}
			for i := range count {
				spec.SubID = uint32(i)
				p.addCondition(spec)
			}
			wantNext := slices.Clone(p.conditions[1:])
			spec.SubID = 0
			var replacement *activeCondition
			var next []*activeCondition
			client.onIcons = func() {
				if replacement == nil {
					replacement, _ = p.addCondition(spec)
				}
				if len(p.conditions) > 0 {
					next = append(next, p.conditions[0])
				}
			}
			p.dispelConditions(conditionDrunk)
			if replacement == nil || !slices.Equal(p.conditions, []*activeCondition{replacement}) {
				t.Error("dispel must preserve the replacement added by the callback")
			}
			if !slices.Equal(next, append(wantNext, replacement)) {
				t.Error("dispel must remove the original conditions in list order")
			}
		})
	}
}

func benchmarkConditionList(count int) []*activeCondition {
	conditions := make([]*activeCondition, count)
	for i := range conditions {
		conditions[i] = &activeCondition{ConditionSpec: ConditionSpec{Type: conditionDrunk, SubID: uint32(i), Ticks: -1}}
	}
	return conditions
}

func BenchmarkTickConditions(b *testing.B) {
	for _, count := range []int{0, 4, 8, 12} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			c := Creature{g: &Game{Now: func() int64 { return 10_000 }}, conditions: benchmarkConditionList(count)}
			b.ReportAllocs()
			for b.Loop() {
				c.tickConditions(500)
			}
		})
	}
}

func BenchmarkDispelConditions(b *testing.B) {
	for _, count := range []int{0, 4, 8, 12} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			conditions := benchmarkConditionList(count)
			live := make([]*activeCondition, count)
			var c Creature
			b.ReportAllocs()
			for b.Loop() {
				copy(live, conditions)
				c.conditions = live
				c.dispelConditions(conditionDrunk)
			}
		})
	}
}
