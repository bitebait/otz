// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

const (
	walk = iota
	speak
	attack
	cast
)

var actionNames = [...]string{"walk", "speak", "attack", "cast"}

type pendingAction struct {
	kind          int
	until         time.Time
	from, to      position.Position
	text          string
	target        string
	mana          uint16
	spoken, spell bool
}

func (r *round) play(g *testclient.Game, a account, index int, counts *[len(actionNames)]actionCount) (string, error) {
	rng := rand.New(rand.NewSource(r.seed + int64(index)))
	kind := rng.Intn(len(actionNames))
	var end, next time.Time
	var pending pendingAction
	for r.ctx.Err() == nil {
		now := time.Now()
		if end.IsZero() && r.onPlateau() {
			end = r.start.Add(r.duration)
			next = r.start.Add(time.Duration(rng.Intn(500)) * time.Millisecond)
		}
		if !end.IsZero() && !now.Before(end) {
			return "", nil
		}
		wake := now.Add(min(r.timeout, 200*time.Millisecond))
		if !end.IsZero() {
			wake = earlier(wake, end)
			if !pending.until.IsZero() && !now.Before(pending.until) {
				if pending.kind == attack {
					if err := g.Attack(0); err != nil {
						return "game_transport", fmt.Errorf("stop attack: %w", err)
					}
				}
				pending = pendingAction{}
			}
			if pending.until.IsZero() && !now.Before(next) {
				p, sent, err := r.sendAction(g, rng, kind, now)
				if err != nil {
					return "game_transport", fmt.Errorf("send %s: %w", actionNames[kind], err)
				}
				if sent {
					counts[kind].Sent++
					pending = p
				}
				kind = (kind + 1) % len(actionNames)
				next = now.Add(time.Duration(900+rng.Intn(401)) * time.Millisecond)
			}
			if pending.until.IsZero() {
				wake = earlier(wake, next)
			} else {
				wake = earlier(wake, pending.until)
			}
		}
		wait := time.Until(wake)
		if wait <= 0 {
			continue
		}
		e, err := g.Wait(func(testclient.Event) bool { return true }, wait)
		g.Hist = nil
		if r.ctx.Err() != nil {
			return "", nil
		}
		if err != nil {
			if errors.Is(err, testclient.ErrReadTimeout) {
				continue
			}
			return "game_transport", fmt.Errorf("receive game event: %w", err)
		}
		if g.V.Removed || e.Op == 0x14 {
			return "game_removed", nil
		}
		if !pending.until.IsZero() && pending.observe(g.V, a.character, e) {
			counts[pending.kind].Confirmed++
			if pending.kind == attack {
				if err := g.Attack(0); err != nil {
					return "game_transport", fmt.Errorf("stop attack: %w", err)
				}
			}
			pending = pendingAction{}
		}
	}
	return "", nil
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (r *round) sendAction(g *testclient.Game, rng *rand.Rand, kind int, now time.Time) (pendingAction, bool, error) {
	p := pendingAction{kind: kind, until: now.Add(min(r.timeout, 1500*time.Millisecond))}
	switch kind {
	case walk:
		p.from = g.V.Pos
		dir := position.Direction(rng.Intn(4))
		offsets := [...]position.Position{{Y: 0xffff}, {X: 1}, {Y: 1}, {X: 0xffff}}
		p.to = p.from.Add(offsets[dir])
		return p, true, g.Move(dir)
	case speak:
		p.text = "training"
		return p, true, g.Say(enums.SPEAK_SAY, p.text)
	case attack:
		id := visibleTarget(g.V, r.target)
		if id == 0 {
			return p, false, nil
		}
		p.until = now.Add(r.timeout)
		p.target = strings.ToLower(g.V.Creatures[id].Name)
		return p, true, g.Attack(id)
	case cast:
		p.text, p.mana = r.spell, g.V.Stats.Mana
		return p, true, g.Say(enums.SPEAK_SAY, p.text)
	}
	return p, false, nil
}

func visibleTarget(v *testclient.View, name string) uint32 {
	var id uint32
	for candidate, pos := range v.CreaturePos {
		c := v.Creatures[candidate]
		// r3777 reserves this ID range for monsters.
		if candidate>>30 != 1 || c == nil || c.Health == 0 ||
			!strings.EqualFold(c.Name, name) || !position.AreInRange3(8, 6, 0, v.Pos, pos) {
			continue
		}
		if id == 0 || candidate < id {
			id = candidate
		}
	}
	return id
}

func (p *pendingAction) observe(v *testclient.View, character string, e testclient.Event) bool {
	switch p.kind {
	case walk:
		return e.Op == 0x6D && e.Old == p.from && e.Pos == p.to && v.Pos == p.to
	case speak:
		return e.Op == 0xAA && e.Text == p.text && strings.EqualFold(e.Name, character)
	case attack:
		// Target health is broadcast. The damage message comes from this character's own hit.
		if e.Op != 0xB4 || e.Class != byte(enums.MSG_STATUS_DEFAULT) || !strings.HasPrefix(e.Text, "You deal ") {
			return false
		}
		_, target, ok := strings.Cut(e.Text, " damage to ")
		if !ok {
			return false
		}
		target = strings.TrimSuffix(strings.ToLower(target), ".")
		return target == p.target || target == "a "+p.target ||
			target == "an "+p.target || target == "the "+p.target
	case cast:
		if e.Op == 0xAA && e.Text == p.text && strings.EqualFold(e.Name, character) {
			p.spoken = true
		}
		if (e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana < p.mana) ||
			(e.Op == 0x8D && e.ID == v.Self && e.Value != 0) {
			p.spell = true
		}
		return p.spoken && p.spell
	}
	return false
}
