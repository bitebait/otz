// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestLuaProfilerCallbackTiming(t *testing.T) {
	var log bytes.Buffer
	d := &Deps{DataDir: t.TempDir() + string(os.PathSeparator), Stack: luavm.NewEnvStack(&log)}
	m := NewScriptRuntime(d)
	m.SetSlowScriptThreshold(1500 * time.Microsecond)
	now := time.Unix(10, 0)
	reads := 0
	d.profiler.now = func() time.Time { reads++; return now }
	actions := NewActions(d)
	in := actions.Interface()
	t.Cleanup(in.Close)
	L := in.State()
	L.SetGlobal("advance", L.NewFunction(func(L *lua.LState) int {
		now = now.Add(time.Duration(L.CheckInt(1)) * time.Microsecond)
		return 0
	}))
	invoke := func(e *Event, elapsed int) bool {
		return e.execEvent("Action::executeUse", position.Position{}, func(*scriptEnv) string { return "" },
			func(L *lua.LState, _ *scriptEnv) int {
				now = now.Add(time.Second)
				L.Push(lua.LNumber(elapsed))
				return 1
			})
	}
	base := filepath.Join(d.DataDir, "actions")
	if err := os.MkdirAll(filepath.Join(base, "scripts"), 0o700); err != nil {
		t.Fatal(err)
	}
	const code = `function onUse(us) advance(us); if us == 1800 then nested() end; return true end`
	if err := os.WriteFile(filepath.Join(base, "scripts", "lever.lua"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	xmlFile := filepath.Join(base, "actions.xml")
	doc, err := tools.ParseXML(xmlFile, []byte(`<actions>
<action itemid="1" script="lever.lua"/>
<action itemid="2" buffer="advance(1700); error('profile failure')"/>
<action itemid="3" buffer="local ="/>
</actions>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range doc.Root.Children {
		if node.Type == tools.ElementNode && !parseEventNodeAt(actions, node, filepath.Join(base, "scripts")+string(os.PathSeparator), false, xmlFile, node.Line) {
			t.Fatalf("failed to register XML line %d", node.Line)
		}
	}
	outer, inner, invalid := actions.ByItemID(1), actions.ByItemID(2), actions.ByItemID(3)
	L.SetGlobal("nested", L.NewFunction(func(*lua.LState) int { invoke(&inner.Event, 0); return 0 }))
	log.Reset()
	for _, us := range []int{1499, 1500, 1800} {
		if !invoke(&outer.Event, us) {
			t.Fatalf("callback failed at %d microseconds", us)
		}
	}
	invoke(&invalid.Event, 0)
	missing := outer.Event
	missing.scriptID = -1
	if invoke(&missing, 0) {
		t.Fatal("missing callback ran")
	}
	for in.ReserveEnv() {
	}
	if invoke(&outer.Event, 1500) {
		t.Fatal("callback ran with a full environment stack")
	}
	in.ReleaseEnv()
	invoke(&inner.Event, 0)
	for d.Stack.Depth() > 0 {
		in.ReleaseEnv()
	}
	if reads != 8 {
		t.Fatalf("clock reads = %d, want 8 for four actual callbacks", reads)
	}
	var slow []string
	for line := range strings.SplitSeq(log.String(), "\n") {
		if strings.HasPrefix(line, "[SLOW-LUA]") {
			slow = append(slow, line)
		}
	}
	wantLog := []string{
		"[SLOW-LUA] actions/scripts/lever.lua:onUse 1ms",
		"[SLOW-LUA] actions/actions.xml:3:onUse 1ms",
		"[SLOW-LUA] actions/scripts/lever.lua:onUse 3ms",
	}
	if !slices.Equal(slow, wantLog) || !strings.Contains(log.String(), "profile failure") {
		t.Fatalf("slow logs = %q, full log = %s", slow, &log)
	}
	stats := m.LuaProfileSnapshot()[0]
	if stats.SlowCalls != 3 || stats.Max != 3500*time.Microsecond || len(stats.Top) != 2 {
		t.Fatalf("actions stats = %+v", stats)
	}
	log.Reset()
	m.CloseCreatureAndGlobalEvents()
	if want := "[TOP-LUA] actions 1 actions/scripts/lever.lua:onUse 3ms\n[TOP-LUA] actions 2 actions/actions.xml:3:onUse 1ms\n"; log.String() != want {
		t.Fatalf("shutdown log = %q, want %q", log.String(), want)
	}
	log.Reset()
	m.SetSlowScriptThreshold(0)
	if !invoke(&outer.Event, 1500) || d.profiler != nil || reads != 8 || log.Len() != 0 {
		t.Fatalf("disabled callback: clock reads = %d, log = %q", reads, &log)
	}
}

func TestLuaProfilerRanking(t *testing.T) {
	var log bytes.Buffer
	d := &Deps{DataDir: "data", Stack: luavm.NewEnvStack(&log)}
	m := &ScriptManager{deps: d}
	initial := m.LuaProfileSnapshot()
	if d.profiler != nil || len(initial) != 6 {
		t.Fatal("disabled profiler allocated state or lacks metric families")
	}
	start := time.Unix(1, 0)
	elapsed := 2 * time.Millisecond
	m.SetSlowScriptThreshold(time.Millisecond)
	d.profiler.now = func() time.Time { return start.Add(elapsed) }
	observe := func(family int, file, event string) {
		d.profiler.finish(d, family, &AuditRegistration{ScriptFile: filepath.Join(d.DataDir, file), Callback: event}, start)
	}
	wantFamilies := []string{"actions", "movements", "creaturescripts", "globalevents", "spells", "npc"}
	for i, name := range wantFamilies {
		if stat := initial[i]; stat.Type != name || stat.SlowCalls != 0 || stat.Max != 0 || stat.Top != nil {
			t.Fatalf("disabled family %d = %+v", i, initial[i])
		}
		observe(i, "one.lua", "onZ")
	}
	for i := 10; i >= 0; i-- {
		observe(0, fmt.Sprintf("%02d.lua", i), "onZ")
	}
	observe(0, "00.lua", "onA")
	elapsed += time.Nanosecond
	observe(0, "10.lua", "onZ")
	elapsed = time.Millisecond
	observe(0, "10.lua", "onZ")
	observe(1, "two\nlines.lua", "on\rEvent")
	if !strings.Contains(log.String(), "[SLOW-LUA] two\\nlines.lua:on\\rEvent 1ms\n") {
		t.Fatal("unescaped log field")
	}
	snapshot := m.LuaProfileSnapshot()
	for i := 1; i < len(snapshot); i++ {
		count := uint64(1)
		if i == 1 {
			count++
		}
		if stat := snapshot[i]; stat.Type != wantFamilies[i] || stat.SlowCalls != count || stat.Max != 2*time.Millisecond {
			t.Fatalf("family %d = %+v", i, stat)
		}
	}
	actions := snapshot[0]
	if actions.SlowCalls != 15 || actions.Max != 2*time.Millisecond+1 || len(actions.Top) != 10 ||
		actions.Top[0].File != "10.lua" || actions.Top[1].File != "00.lua" || actions.Top[1].Event != "onA" ||
		actions.Top[2].File != "00.lua" || actions.Top[2].Event != "onZ" || actions.Top[9].File != "07.lua" {
		t.Fatalf("actions stats = %+v", actions)
	}
	first := actions.Top[0]
	actions.Top[0] = LuaProfileEntry{}
	if next := m.LuaProfileSnapshot()[0]; next.Top[0] != first || next.SlowCalls != actions.SlowCalls {
		t.Fatalf("snapshot mutated the profiler: %+v", next)
	}
}

func TestLuaProfilerMonsterSpell(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "spells/scripts/combat.lua", `
		local combat = createCombatObject()
		function onCastSpell(cid, var) return true end
	`)
	m, host, log := newMonsterSpellManager(root)
	spell := datapack.MonsterSpell{Kind: datapack.MonsterSpellScripted, Script: "combat.lua"}
	if ok, warnings := m.Spells.LoadMonsterSpellScript(&spell); !ok || len(warnings) != 0 {
		t.Fatalf("load combat spell: %v", warnings)
	}
	m.SetSlowScriptThreshold(time.Millisecond)
	now := time.Unix(1, 0)
	m.deps.profiler.now = func() time.Time { now = now.Add(time.Millisecond); return now }
	caster := host.add(newFakePlayer(0x40000001, "Monster", testPos))
	if !NewHooks(m).castMonsterSpell(caster, nil, spell) {
		t.Fatal(log.String())
	}
	stats := m.LuaProfileSnapshot()[4]
	want := LuaProfileEntry{File: "spells/scripts/combat.lua", Event: "onCastSpell", Peak: time.Millisecond}
	if stats.Type != "spells" || stats.SlowCalls != 1 || !slices.Equal(stats.Top, []LuaProfileEntry{want}) {
		t.Fatalf("combat spell stats = %+v", stats)
	}
	if !strings.Contains(log.String(), "[SLOW-LUA] spells/scripts/combat.lua:onCastSpell 1ms\n") {
		t.Fatal(log.String())
	}
}

type luaProfilerNPCScripts struct {
	*Hooks
	npc *world.NPC
}

func (s *luaProfilerNPCScripts) LoadNPC(npc *world.NPC, def *datapack.NpcType) bool {
	s.npc = npc
	return s.Hooks.LoadNPC(npc, def)
}

func TestLuaProfilerNPC(t *testing.T) {
	w, _, npcWithoutScript, _, player, _ := newNPCFixture(t)
	def := npcProbeDefinition(t, `
		function onThink() end
		function answer() return true end
		function fallbackAnswer() return true end
	`)
	scripts := &luaProfilerNPCScripts{Hooks: w.hooks}
	w.host.g.Scripts = scripts
	if !w.host.g.PrepareNPC(def, testPos, 1, position.NORTH) {
		t.Fatal(w.log.String())
	}
	w.m.SetSlowScriptThreshold(time.Millisecond)
	now := time.Unix(1, 0)
	reads := 0
	w.d.profiler.now = func() time.Time { reads++; now = now.Add(time.Millisecond); return now }
	w.hooks.OnNPCAppear(scripts.npc, &player.Creature) // No onCreatureAppear registered.
	w.hooks.OnNPCThink(scripts.npc)
	xmlFile := filepath.Join(w.d.DataDir, "npc", "lib", "dialogue.xml")
	if _, ok := w.hooks.RunNPCAction(scripts.npc, player, world.NPCActionContext{
		Code: "answer", XMLFile: xmlFile, Line: 17,
	}); !ok {
		t.Fatal(w.log.String())
	}
	if _, ok := w.hooks.RunNPCAction(npcWithoutScript, player, world.NPCActionContext{
		Code: "fallbackAnswer", XMLFile: xmlFile, Line: 19,
	}); !ok {
		t.Fatal(w.log.String())
	}
	if _, ok := w.hooks.RunNPCAction(scripts.npc, player, world.NPCActionContext{
		Code: `error("npc profile failure")`, Temporary: true, XMLFile: xmlFile, Line: 23,
	}); ok {
		t.Fatal("expected NPC Lua error")
	}
	stats := w.m.LuaProfileSnapshot()[5]
	if reads != 8 || stats.SlowCalls != 4 || stats.Max != time.Millisecond || len(stats.Top) != 4 {
		t.Fatalf("NPC clock reads = %d, stats = %+v", reads, stats)
	}
	source := luaProfilePath(w.d.DataDir, def.Script())
	if !strings.Contains(w.log.String(), "[SLOW-LUA] "+source+":onThink 1ms\n") ||
		!strings.Contains(w.log.String(), "[SLOW-LUA] "+source+":answer 1ms\n") ||
		!strings.Contains(w.log.String(), "[SLOW-LUA] npc/lib/dialogue.xml:19:fallbackAnswer 1ms\n") ||
		!strings.Contains(w.log.String(), "[SLOW-LUA] npc/lib/dialogue.xml:23:ACTION_SCRIPT 1ms\n") ||
		!slices.Contains(stats.Top, LuaProfileEntry{File: "npc/lib/dialogue.xml:23", Event: "ACTION_SCRIPT", Peak: time.Millisecond}) {
		t.Fatalf("NPC callback origins: %+v", stats.Top)
	}
}

func luaProfilerDisabledCallback(t testing.TB) func() bool {
	t.Helper()
	d := &Deps{Stack: luavm.NewEnvStack(io.Discard)}
	d.installEnvHook()
	in := luavm.New(luavm.Options{Stack: d.Stack})
	in.InitState()
	t.Cleanup(in.Close)
	if !in.LoadBuffer("function onUse() return true end") {
		t.Fatal(in.LastError())
	}
	e := newEvent(d, in)
	e.scripted, e.scriptID = eventScriptTrue, in.GetEvent("onUse")
	e.audit = AuditRegistration{Mechanism: "actions", Callback: "onUse"}
	args := func(*lua.LState, *scriptEnv) int { return 0 }
	if !e.execEvent("onUse", position.Position{}, nil, args) {
		t.Fatal("callback failed")
	}
	return func() bool { return e.execEvent("onUse", position.Position{}, nil, args) }
}

func TestLuaProfilerDisabledAllocs(t *testing.T) {
	call := luaProfilerDisabledCallback(t)
	if allocs := testing.AllocsPerRun(100, func() {
		if !call() {
			t.Fatal("callback failed")
		}
	}); allocs != 0 {
		t.Fatalf("disabled profiler callback allocated %g per call", allocs)
	}
}

func BenchmarkLuaProfilerDisabled(b *testing.B) {
	call := luaProfilerDisabledCallback(b)
	b.ReportAllocs()
	for b.Loop() {
		if !call() {
			b.Fatal("callback failed")
		}
	}
}
