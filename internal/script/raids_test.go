// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
)

func TestRaidBufferStringVeto(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "-- raid fixture")
	m := NewScriptRuntime(&Deps{DataDir: root + "/", Stack: luavm.NewEnvStack(io.Discard)})
	m.ResetRaidVM()
	t.Cleanup(m.CloseRaidVM)
	hooks := NewHooks(m)

	for _, tc := range []struct {
		result string
		want   bool
	}{
		{`"no"`, false},
		{`"yes"`, true},
		{`nil`, true},
	} {
		if got := hooks.RunRaidScript("_result = " + tc.result); got != tc.want {
			t.Errorf("_result = %s: dispatch returned %t, want %t", tc.result, got, tc.want)
		}
	}
}

func TestRegisteredRaidBuffersFollowCatalog(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "-- empty fixture")
	writeFixture(t, root, "raids/lib/base.lua", "order = 'lib'")
	writeFixture(t, root, "raids/scripts/tail.lua", "order = order .. 'file'; function onRaid() return true end")
	writeFixture(t, root, "raids/raids.xml", `<raids><raid name="Probe" file="probe.xml" interval2="1" margin="0"/></raids>`)
	const body = "assert(order == 'libfile'); _result = false"
	const alternate = "assert(order == 'libfile'); _result = true"
	writeFixture(t, root, "raids/probe.xml", `<raid>
		<script delay="125"><![CDATA[`+body+`]]></script>
		<script delay="150"><![CDATA[`+body+`]]></script>
		<script delay="175"><![CDATA[`+alternate+`]]></script>
		<script delay="200" file="tail.lua"/>
	</raid>`)
	attempts := 0
	var log bytes.Buffer
	m := NewScriptRuntime(&Deps{DataDir: root + string(filepath.Separator), Stack: luavm.NewEnvStack(&log), onBufferCompile: func() { attempts++ }})
	t.Cleanup(m.CloseRaidVM)
	hooks := NewHooks(m)
	catalog, warnings, err := datapack.LoadRaidsWith(filepath.Join(root, "raids", "raids.xml"), datapack.RaidOptions{ConfigureScript: hooks.ConfigureRaidScript})
	if err != nil || len(warnings) != 0 || catalog.Len() != 1 || attempts != 0 {
		t.Fatalf("configuring raid: %v, %v, attempts %d", err, warnings, attempts)
	}
	raid := catalog.At(0)
	for range 2 {
		for index, event := range raid.Events()[:3] {
			if got := hooks.RunRegisteredRaidBuffer(raid, index, event.(datapack.RaidScriptEvent).Buffer); got != (index == 2) {
				t.Fatalf("raid event %d: %t, log %s", index, got, &log)
			}
		}
	}
	cells := m.raidBuffers[raid]
	if attempts != 3 || cells[0] == cells[1] || len(cells) != 3 || log.Len() != 0 {
		t.Fatalf("cached %d events, attempts %d, log %s", len(cells), attempts, &log)
	}
	vm := m.RaidInterface()
	hooks.RetainRaidBuffers(catalog)
	if m.raidBuffers[raid][0] != cells[0] {
		t.Fatal("publishing the same definition discarded its buffer")
	}
	hooks.RetainRaidBuffers(nil)
	if len(m.raidBuffers) != 0 || m.RaidInterface() != vm {
		t.Fatal("retiring the definition must discard its buffers and preserve the VM")
	}
	hooks.RunRegisteredRaidBuffer(raid, 0, body)
	m.ResetRaidVM()
	if attempts != 4 || len(m.raidBuffers) != 0 || vm.State() != nil {
		t.Fatalf("reset left old cache or VM, attempts %d", attempts)
	}
}

func TestSummonAndConvinceDatapack(t *testing.T) {
	w := newTestWorld(t)
	if got := w.hooks.OnSpellSay(nil, "utevo res \"Rat\""); got != enums.RET_NOERROR || w.host.summonName != "Rat" {
		t.Fatalf("utevo res: return %v, name %q", got, w.host.summonName)
	}
	if !slices.Equal(w.host.spellCalls, []string{"checkspell", "summon", "post", "say"}) {
		t.Fatalf("utevo res: %v", w.host.spellCalls)
	}
	w.loadSpells(t, `<spells><instant name="Summon Test" words="summon creature" event="function" value="summonMonster"/></spells>`)
	w.host.spellCalls = nil
	if ret := w.hooks.OnSpellSay(nil, "summon creature"); ret != enums.RET_NOERROR || w.host.summonName != "" ||
		!slices.Equal(w.host.spellCalls, []string{"checkpos", "summon", "post", "say"}) {
		t.Fatalf("summon without a parameter: return %v, name %q, calls %v", ret, w.host.summonName, w.host.spellCalls)
	}
	rune := w.m.Spells.GetRuneSpell(2290)
	item := w.host.g.CreateItem(2290, 1)
	w.host.spellCalls = nil
	w.host.refuseNativeSpell = true
	pos := position.FromPosition(testPos, 4)
	if rune.executeUse(w.p, item, pos, pos, false, 0x40000001) || len(w.host.transforms) != 0 ||
		!slices.Equal(w.host.spellCalls, []string{"checkrune", "convince"}) {
		t.Fatalf("rejected rune: calls %v, transformations %v", w.host.spellCalls, w.host.transforms)
	}
	w.host.spellCalls = nil
	w.host.refuseNativeSpell = false
	if !rune.executeUse(w.p, item, pos, pos, false, 0x40000001) || w.host.convincePos != testPos ||
		!slices.Equal(w.host.spellCalls, []string{"checkrune", "convince", "post"}) ||
		len(w.host.transforms) != 1 || w.host.transforms[0].count != 0 {
		t.Fatalf("accepted rune: calls %v, position %v, transformations %v", w.host.spellCalls, w.host.convincePos, w.host.transforms)
	}
}

func writeFixture(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestRaidAndManagerVMs(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "order = 'base'")
	writeFixture(t, root, "raids/lib/02.lua", "order = order .. '2'")
	writeFixture(t, root, "raids/lib/01.lua", "order = order .. '1'")
	writeFixture(t, root, "raids/scripts/top.lua", "order = order .. 'top'; function onRaid() order = order .. 'run'; return true end")
	writeFixture(t, root, "raids/scripts/noevent.lua", "order = order .. 'noevent'")
	writeFixture(t, root, "raids/raids.xml", "<raids><raid name=\"Probe\" file=\"probe.xml\" interval2=\"1\" margin=\"0\"/></raids>")
	writeFixture(t, root, "raids/probe.xml", "<raid>"+
		"<script delay=\"125\"><![CDATA[assert(order == 'base12top' and onRaid == nil); _result = false]]></script>"+
		"<script delay=\"150\" file=\"top.lua\"><![CDATA[error('file inline ran')]]></script></raid>")
	host := newFakeHost(nil)
	scheduler := newFakeScheduler()
	var logs, stdout bytes.Buffer
	stack := luavm.NewEnvStack(&logs)
	d := &Deps{DataDir: root + "/", Stack: stack, Scheduler: scheduler}
	setTestPorts(d, host)
	d.Binder = NewBinder(BinderOptions{Stdout: &stdout, Clog: &logs, Cerr: &logs, Stack: stack})
	m := NewScriptManager(d)
	m.InitManager()
	t.Cleanup(m.CloseManager)
	t.Cleanup(m.CloseRaidVM)
	raids, warnings, err := datapack.LoadRaidsWith(filepath.Join(root, "raids", "raids.xml"), datapack.RaidOptions{
		ConfigureScript: NewHooks(m).ConfigureRaidScript,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("diagnostics for the valid file: %v", warnings)
	}
	events := raids.At(0).Events()
	if len(events) != 2 {
		t.Fatalf("events = %v", events)
	}
	buffer := events[0].(datapack.RaidScriptEvent).Buffer
	if before := m.raidVM.GlobalString("order", ""); before != "base12top" {
		t.Fatalf("top-level execution: %q", before)
	}
	if m.RunRaidScript(buffer) || !m.RunRaidScript("error('buffer failed')") {
		t.Fatalf("buffer result and veto: %s", &logs)
	}
	file := events[1].(datapack.RaidScriptEvent).File
	if !m.RunRaidScriptFile(file) || m.raidVM.GlobalString("order", "") != "base12toprun" {
		t.Fatalf("callback from file: %s", &logs)
	}
	m.RunRaidScript("addEvent(function() error('old timer ran') end, 25)")
	oldTimer := scheduler.pending[scheduler.next]
	m.ResetRaidVM()
	if m.RunRaidScriptFile(file) {
		t.Fatal("callback from file survived reset")
	}
	if len(scheduler.pending) != 0 || !slices.Equal(scheduler.stopped, []uint64{1}) {
		t.Fatalf("timers at reset: %v", scheduler.stopped)
	}
	oldTimer()
	if strings.Contains(logs.String(), "old timer ran") ||
		!m.RunRaidScript("assert(order == 'base'); _result = true") {
		t.Fatalf("state after reset: %s", &logs)
	}

	src := datapack.RaidScriptSource{LibDir: root + "/missing/", ScriptsDir: root + "/raids/scripts/", HasFile: true, File: "noevent.lua"}
	ok, warnings := m.ConfigureRaidScript(src)
	if ok || len(warnings) != 2 || !strings.Contains(warnings[0].Msg, "Cannot load raids/lib/") ||
		!strings.Contains(warnings[1].Msg, "Event onRaid not found") {
		t.Fatalf("diagnostics for the file without onRaid: %v, %v", ok, warnings)
	}
	src.LibDir, src.File = root+"/raids/lib/", ""
	ok, warnings = m.ConfigureRaidScript(src)
	if ok || len(warnings) != 3 || !strings.Contains(warnings[0].Msg, "LuaInterface::loadFile") ||
		!strings.Contains(warnings[1].Msg, "Event::loadScript") || !strings.Contains(warnings[2].Msg, "cannot open") {
		t.Fatalf("diagnostics for the empty file: %v, %v", ok, warnings)
	}

	logs.Reset()
	if !m.ExecManagerLua("assert(order == 'base'); order = 'manager'; std.clog('log'); std.cerr('err'); std.cout('out')") ||
		!m.ExecManagerLua("assert(order == 'manager'); error('manager runtime')") ||
		!m.ExecManagerLua("if") || stack.Depth() != 0 {
		t.Fatalf("Manager execution: %s, depth %d", &logs, stack.Depth())
	}
	if !strings.HasPrefix(logs.String(), "log\nerr\n") || !strings.Contains(logs.String(), "[Error - Manager Interface]") ||
		strings.Contains(logs.String(), "out\n") || stdout.String() != "out\n" {
		t.Fatalf("Manager output: clog/cerr %q, cout %q", &logs, &stdout)
	}
	for i := 0; i < luavm.MaxEnvDepth; i++ {
		if !stack.Reserve() {
			t.Fatal("premature environment reservation")
		}
	}
	if m.ExecManagerLua("order = 'wrong'") || stack.Depth() != luavm.MaxEnvDepth {
		t.Fatal("Manager accepted a reservation with a full stack")
	}
	for stack.Depth() != 0 {
		stack.Release()
	}
	if got := m.managerVM.GlobalString("order", ""); got != "manager" {
		t.Fatalf("Manager globals: %q", got)
	}
}
