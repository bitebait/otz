// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"path/filepath"
	"runtime"
	"testing"
	"weak"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/world"
)

func TestRegisteredNPCBufferMatchesDirect(t *testing.T) {
	w, _, a, b, p, q := newNPCFixture(t)
	attempts := 0
	w.d.onBufferCompile = func() { attempts++ }
	const code = `
		assert(__tfs_npc_action_args == nil and _G.cid == nil and select("#", ...) == 0)
		local function value() return (#itemlist + 1) ^ 2 end
		_state.s1, _state.s2 = text, name
		_state.n1, _state.n2 = #text, text:byte(-1)
		_state.topic = value()
	`
	record := &datapack.NpcAction{Kind: datapack.NpcActionScript, StrValue: code}
	call := world.NPCActionContext{Temporary: true, Code: code, Text: "a\"\\\n\r\x00\xe1"}
	direct, ok := w.hooks.RunNPCAction(a, p, call)
	if !ok || direct.S1 != "a\"\\\n\r" || direct.N1 != int32(len(call.Text)) ||
		direct.N2 != 0xe1 || direct.Topic != 1 || attempts != 0 {
		t.Fatalf("direct action state %+v and %d cache attempts, log %s", direct, attempts, w.log)
	}

	call.Action = record
	first, second := w.d.newNPCInterface(), w.d.newNPCInterface()
	defer first.Close()
	defer second.Close()
	player := w.hooks.wrapPlayer(p)
	if got, ok := w.hooks.runNPCActionBuffer(first, a, player, call, nil); !ok || got != direct {
		t.Fatalf("first temporary VM state %+v, want %+v", got, direct)
	}
	call.Items = []world.NPCListItem{{ItemID: 2006}, {ItemID: 1987}}
	want := direct
	want.Topic = 9
	if got, ok := w.hooks.runNPCActionBuffer(second, a, player, call, nil); !ok || got != want {
		t.Fatalf("second temporary VM state %+v, log %s", got, w.log)
	}
	first.Close()
	if first.State() != nil || second.State().GetTop() != 0 || attempts != 1 {
		t.Fatalf("temporary VMs did not isolate their state, cache attempts %d", attempts)
	}
	if got, ok := w.hooks.RunNPCAction(b, q, call); !ok || got.S2 != "Other" || attempts != 2 {
		t.Fatalf("second NPC did not get its own entry: %+v, attempts %d", got, attempts)
	}
	rt := &w.m.npc
	kept := rt.actionBuffers[b][record]
	w.hooks.DiscardNPC(a)
	if len(rt.actionBuffers) != 1 || rt.actionBuffers[b][record] != kept {
		t.Fatal("discarding one NPC changed the other NPC's cache")
	}
	if !w.hooks.LoadNPC(b, npcProbeDefinition(t, "-- replacement")) || len(rt.actionBuffers) != 0 {
		t.Fatalf("new definition retained old actions, log %s", w.log)
	}
	w.hooks.RunNPCAction(b, q, call)
	w.hooks.ResetNPCVM()
	if attempts != 3 || len(rt.actionBuffers) != 0 {
		t.Fatalf("reset retained an earlier catalog or failed to recompile, attempts %d", attempts)
	}

	const broken = `addEvent(function() error("stale NPC timer") end, 50); error("action failed")`
	call.Code = broken
	call.Action = &datapack.NpcAction{Kind: datapack.NpcActionScript, StrValue: broken}
	if got, ok := w.hooks.RunNPCAction(b, q, call); ok || got != call.State {
		t.Fatalf("failed temporary action returned %+v, success %t", got, ok)
	}
	if len(w.sched.pending) != 0 || len(w.sched.stopped) == 0 {
		t.Fatal("failed action retained its timer")
	}
}

func TestRegisteredNPCBufferLifetime(t *testing.T) {
	checkRegisteredNPCBufferLifetime(t, 3)
}

func checkRegisteredNPCBufferLifetime(t *testing.T, runs int) {
	t.Helper()
	w, _, npc, _, player, _ := newNPCFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "")
	writeFixture(t, root, "npc/lib/npc.lua", "library_loaded = true")
	w.d.DataDir = root + string(filepath.Separator)
	attempts := 0
	w.d.onBufferCompile = func() { attempts++ }
	const code = `assert(library_loaded); _state.topic = 2 ^ 3`
	action := &datapack.NpcAction{Kind: datapack.NpcActionScript, StrValue: code}
	call := world.NPCActionContext{Temporary: true, Code: code, Action: action}

	fire := func() {
		t.Helper()
		if got, ok := w.hooks.RunNPCAction(npc, player, call); !ok || got.Topic != 8 {
			t.Fatalf("temporary action state %+v, log %s", got, w.log)
		}
	}
	for range runs {
		fire()
	}
	rt := &w.m.npc
	if attempts != 1 || len(rt.actionBuffers) != 1 || len(rt.actionBuffers[npc]) != 1 {
		t.Fatalf("compile attempts = %d, live NPCs with entries = %d", attempts, len(rt.actionBuffers))
	}
	for i := range 4 {
		retired := weak.Make(rt.actionBuffers[npc][action])
		if i%2 == 0 {
			w.hooks.DiscardNPC(npc)
		} else {
			w.hooks.ResetNPCVM()
		}
		fire()
		runtime.GC()
		if retired.Value() != nil || attempts != i+2 || len(rt.actionBuffers[npc]) != 1 {
			t.Fatalf("cycle %d retained a retired entry or took %d compilation attempts", i, attempts)
		}
	}
}

func BenchmarkNPCActionBuffer(b *testing.B) {
	d, log := realDeps(b)
	host := newFakeHost(nil)
	setTestPorts(d, host)
	m := NewScriptManager(d)
	h := NewHooks(m)
	b.Cleanup(h.ResetNPCVM)
	npc := new(world.NPC)
	player := host.add(newFakePlayer(0x10000001, "Tester", testPos))
	host.testNPCHost = &npcTestHost{hooks: h, states: make(map[uint32]world.NPCState)}
	const code = `local function calculate() return 2 ^ 3 end; _state.topic = calculate()`
	base := world.NPCActionContext{Temporary: true, Code: code}
	cached := base
	cached.Action = &datapack.NpcAction{Kind: datapack.NpcActionScript, StrValue: code}

	b.Run("library", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d.newNPCInterface().Close()
		}
	})
	for _, mode := range []struct {
		name   string
		call   world.NPCActionContext
		entire bool
	}{
		{name: "action-direct", call: base},
		{name: "action-warm", call: cached},
		{name: "response-direct", call: base, entire: true},
		{name: "response-warm", call: cached, entire: true},
	} {
		b.Run(mode.name, func(b *testing.B) {
			if _, ok := h.runTemporaryNPCAction(npc, player, mode.call, nil); !ok {
				b.Fatal(log.String())
			}
			b.ReportAllocs()
			for b.Loop() {
				if mode.entire {
					if _, ok := h.runTemporaryNPCAction(npc, player, mode.call, nil); !ok {
						b.Fatal(log.String())
					}
					continue
				}
				b.StopTimer()
				in := d.newNPCInterface()
				b.StartTimer()
				state, ok := h.runNPCActionBuffer(in, npc, player, mode.call, nil)
				b.StopTimer()
				in.Close()
				b.StartTimer()
				if !ok || state.Topic != 8 {
					b.Fatalf("state %+v, log %s", state, log)
				}
			}
		})
	}
}
