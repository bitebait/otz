// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestApocalypseModWaveSequence860(t *testing.T) {
	checkApocalypseWaveSequence860(t, false)
}

func checkApocalypseWaveSequence860(t *testing.T, wallClock bool) {
	const words, mana, manaAfter = "exevo mas lux", 1500, 600
	const fire, blast = enums.MAGIC_EFFECT_HITBY_FIRE, enums.MAGIC_EFFECT_EXPLOSION_DAMAGE
	// Distinct samples span math.random(1000, 4000), including both endpoints.
	delays := []int{1000, 1250, 1800, 2600, 4000}
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: placePlayersInSpellArena(
			gameTestCharacter{voc: 1, level: 40, mana: mana},
			gameTestCharacter{voc: 4, level: 50},
		),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	center, target := alice.V.Pos, bob.V.Pos
	area := expectedSpellArea(center, -5, -5,
		"00000100000",
		"00011111000",
		"00111111100",
		"01111111110",
		"01111111110",
		"11111111111",
		"01111111110",
		"01111111110",
		"00111111100",
		"00011111000",
		"00000100000",
	)
	reg := script.AuditRegistration{
		Mechanism: "spells", Selector: script.AuditSelector{Kind: "words", Name: words},
		XMLFile: "mods/customspells.xml", XMLIndex: 7, XMLLine: 12,
		ScriptFile: "mods/scripts/customspells/apocalypse.lua", Callback: "onCastSpell", Mode: script.AuditScript,
	}
	type schedule struct {
		pos          position.Position
		count, delay int
		at           time.Time
	}
	requests := map[uint32]schedule{}
	type dispatch struct {
		calls   []script.AuditCall
		entered time.Time
	}
	dispatched := map[uint32]dispatch{}
	var currentID uint32
	var initialRolls, delayRolls, duplicateIDs int
	var setupErr error
	clock := &gameEventClock{Queue: w.s.Queue}
	now := time.Now
	tolerance := 25 * time.Millisecond
	if !wallClock {
		now = func() time.Time { return time.UnixMilli(clock.now) }
		tolerance = 0
	}
	w.onQueue(func(g *world.Game) {
		if !wallClock {
			w.s.scriptDeps.Scheduler = scriptEventClock{clock}
		}
		g.PlayerSetFightModes(alice.V.Self, world.FIGHTMODE_BALANCED, world.CHASEMODE_STANDSTILL, world.SECUREMODE_OFF)
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration != reg {
				return
			}
			d := dispatched[call.TimerID]
			d.calls = append(d.calls, call)
			if call.Phase == script.AuditEnter {
				currentID, d.entered = call.TimerID, now()
			} else {
				currentID = 0
			}
			dispatched[call.TimerID] = d
		})
		L := w.s.Scripts.Spells.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			lo, hi := L.CheckInt(1), L.CheckInt(2)
			switch {
			case lo == 0 && hi == 1 && currentID == 0:
				initialRolls++
				L.Push(lua.LNumber(1)) // Exercise the immediate wave across the entire area.
			case lo == 1000 && hi == 4000:
				index := requests[currentID].count
				if index >= len(delays) {
					L.RaiseError("RNG roll after the last wave")
					return 0
				}
				delayRolls++
				L.Push(lua.LNumber(delays[index]))
			default:
				L.RaiseError("unexpected Apocalypse roll: %d, %d", lo, hi)
				return 0
			}
			return 1
		}))
		L.SetGlobal("observeWaveSchedule", L.NewFunction(func(L *lua.LState) int {
			id := uint32(L.CheckInt(1))
			if _, exists := requests[id]; exists {
				duplicateIDs++
			}
			requests[id] = schedule{
				pos:   gameTestPosition(int32(L.CheckInt(4)), int32(L.CheckInt(5)), int32(L.CheckInt(6))),
				count: L.CheckInt(2), delay: L.CheckInt(3), at: now(),
			}
			return 0
		}))
		setupErr = L.DoString(`
			local schedule = addEvent
			addEvent = function(callback, delay, param)
				local id = schedule(callback, delay, param)
				observeWaveSchedule(id, param.count, delay, param.pos.x, param.pos.y, param.pos.z)
				return id
			end
		`)
	})
	if setupErr != nil {
		t.Fatal(setupErr)
	}
	startAlice, startBob, initialHP := len(alice.Hist), len(bob.Hist), bob.V.Stats.Health
	immediate := w.sendAndObserveGameAction(alice, func() error { return alice.Say(enums.SPEAK_SAY, words) }, func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == manaAfter
	})["Alice"]
	// doSendMagicEffect sends fire across the area. combatChangeHealth also sends
	// Fire damage adds an impact at the target to the spell's area effects.
	fireArea := maps.Clone(area)
	fireArea[target]++
	requireSpellTileEffects(t, spellEffectsByTile(immediate, fire), fireArea)
	requireSpellTileEffects(t, spellEffectsByTile(immediate, blast), area)

	if !wallClock {
		for _, delay := range delays {
			w.onQueue(func(*world.Game) { clock.advance(int64(delay)) })
			w.syncClient(alice)
			w.syncClient(bob)
		}
	}
	wantPackets := (1 + len(delays)) * len(area)
	deadline := time.Now().Add(16 * time.Second)
	seenUntil, nBlast := startAlice, 0
	if _, err := alice.Wait(func(testclient.Event) bool {
		for _, e := range alice.Hist[seenUntil:] {
			if e.Op == 0x83 && e.Value == uint32(blast) {
				nBlast++
			}
		}
		seenUntil = len(alice.Hist)
		return nBlast >= wantPackets
	}, time.Until(deadline)); err != nil {
		t.Fatalf("8.60: %d of %d: %v", nBlast, wantPackets, err)
	}
	w.syncClient(alice)
	w.syncClient(bob)

	allEffects := map[position.Position][]uint32{}
	for _, e := range alice.Hist[startAlice:] {
		if e.Op == 0x83 && (e.Value == uint32(fire) || e.Value == uint32(blast)) {
			allEffects[e.Pos] = append(allEffects[e.Pos], e.Value)
		}
	}
	var ordinary, hitTile []uint32
	for range 1 + len(delays) {
		ordinary = append(ordinary, uint32(fire), uint32(blast))
		hitTile = append(hitTile, uint32(fire), uint32(fire), uint32(blast))
	}
	for at := range area {
		wantEffects := ordinary
		if at == target {
			wantEffects = hitTile
		}
		if got := allEffects[at]; !slices.Equal(got, wantEffects) {
			t.Errorf("waves at %v: received %v, want %v", at, got, wantEffects)
		}
	}
	for at := range allEffects {
		if area[at] == 0 {
			t.Errorf("wave out of the area at %v", at)
		}
	}

	// apocalypse.lua: fixed -100 per doAreaCombatHealth call, halved in direct PvP.
	var hpChanges []uint16
	hp, hits := initialHP, 0
	damageText := matchesSpellDamageAt(target, 50)
	for _, e := range bob.Hist[startBob:] {
		if e.Op == 0xA0 && e.Stats != nil && e.Stats.Health != hp {
			hp = e.Stats.Health
			hpChanges = append(hpChanges, hp)
		}
		if damageText(e) {
			hits++
		}
	}
	wantHP := make([]uint16, 1+len(delays))
	for i := range wantHP {
		wantHP[i] = initialHP - 50*uint16(i+1)
	}
	if !slices.Equal(hpChanges, wantHP) || hits != len(wantHP) {
		t.Errorf("Apocalypse damage at 8.60: HP %v, %d damage numbers 50; want %v, %d numbers", hpChanges, hits, wantHP, len(wantHP))
	}

	w.onQueue(func(*world.Game) { w.s.Scripts.SetAuditObserver(nil) })
	wantTimers := len(area) * len(delays)
	if len(requests) != wantTimers || len(dispatched) != wantTimers+1 || duplicateIDs != 0 || initialRolls != len(area) || delayRolls != wantTimers {
		t.Fatalf("area %d: initial raffles %d; late raffles %d; requests %d (%d Repeat rds); dispatches %d",
			len(area), initialRolls, delayRolls, len(requests), duplicateIDs, len(dispatched))
	}
	parent := dispatched[0].calls
	checkScriptCallEnterExit(t, parent, reg, true)
	type wave struct {
		pos   position.Position
		count int
	}
	byWave := map[wave]script.AuditCall{}
	for id, request := range requests {
		if area[request.pos] == 0 || request.count < 1 || request.count > len(delays) || request.delay != delays[request.count-1] {
			t.Errorf("invalid request from timer %d: %+v", id, request)
			continue
		}
		run := dispatched[id]
		timer := requireScriptTimerCallPair(t, run.calls, reg.Callback)
		if id == 0 || timer.TimerID != id || timer.TimerVM != "Spell Interface" || timer.Registration != reg {
			t.Errorf("Timer origin %d: %+v", id, timer)
		}
		if elapsed := run.entered.Sub(request.at); elapsed < time.Duration(request.delay)*time.Millisecond-tolerance {
			t.Errorf("timer %d in %v wave %d: fired after %v, requested %d ms", id, request.pos, request.count, elapsed, request.delay)
		}
		key := wave{request.pos, request.count}
		if _, exists := byWave[key]; exists {
			t.Errorf("Repeated timer to %+v", key)
		}
		byWave[key] = timer
	}
	for at := range area {
		pred := parent[0].ID
		for count := 1; count <= len(delays); count++ {
			timer, ok := byWave[wave{at, count}]
			if !ok || timer.ScheduledBy != pred {
				t.Errorf("chain at %v, wave %d: timer %d father %d, want father %d", at, count, timer.TimerID, timer.ScheduledBy, pred)
			}
			pred = timer.ID
		}
	}
}
