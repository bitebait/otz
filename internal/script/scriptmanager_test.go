// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func FuzzScriptModsXML(f *testing.F) {
	const seed = `<mod name="sample" enabled="yes">
		<description><![CDATA[sample description]]></description>
		<quest/><item id="100"/><outfit/><item/>
		<lib name="Shared"><![CDATA[return 1]]></lib>
		<config name="shared"><![CDATA[return 2]]></config>
		<action itemid="100" script="cdata"><![CDATA[return true]]></action>
	</mod>`
	const disabled = `<mod name="disabled" enabled="no"><quest/><item id="100"/><outfit/><lib name="off">return 1</lib></mod>`
	const unnamed = `<mod enabled="yes"><item id="100"/></mod>`
	const truncated = `<mod name="broken" enabled="yes"><item id="100"/>`
	const wrongRoot = `<mods><item id="100"/></mods>`
	f.Add(seed)
	f.Add(disabled)
	f.Add(unnamed)
	f.Add(truncated)
	f.Add(wrongRoot)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		d := fuzzDeps(t)
		d.ModsDir = t.TempDir() + "/"
		d.ReadXML = func(path string) (*tools.XMLDoc, error) {
			return fuzzReadXML(path, source)
		}
		writeFile(t, d.ModsDir+"fuzz.xml", "")
		m := NewScriptManager(d)
		defer closeModVMs(m)
		var calls []string
		var itemIDs []int32
		m.Handlers = ModHandlers{
			Quest: func(*tools.XMLNode, bool) { calls = append(calls, "quest") },
			Item: func(_ *tools.XMLNode, id int32) {
				calls = append(calls, "item")
				itemIDs = append(itemIDs, id)
			},
			Outfit: func(*tools.XMLNode) { calls = append(calls, "outfit") },
		}
		if !m.LoadMods() || !m.modsLoaded {
			t.Fatal("cannot load the fixture mod directory")
		}
		checkModStacks(t, m)
		s := m.ModStats()
		if s.Files != 1 || s.Loaded+s.Failed != 1 || ((s.Disabled > 0 || s.Failed > 0) && (len(calls) != 0 || s.Libs != 0)) {
			t.Fatalf("inconsistent mod results: %+v, calls %v", s, calls)
		}
		switch source {
		case seed:
			mods, lib := m.Mods(), m.Libs()["shared"]
			action := m.Actions.ByItemID(100)
			if len(mods) != 1 || !mods[0].Enabled || mods[0].Description != "sample description" ||
				!slices.Equal(calls, []string{"quest", "item", "outfit"}) ||
				!slices.Equal(itemIDs, []int32{100}) || s.Events["actions"] != 1 ||
				action == nil || action.ScriptID() == 0 ||
				s.Libs != 1 || lib.First != "fuzz.xml" || lib.Second != "return 1" {
				t.Fatalf("unexpected enabled mod: %+v, lib %+v, calls %v", mods, lib, calls)
			}
		case disabled:
			mods := m.Mods()
			if s.Disabled != 1 || len(mods) != 1 || mods[0].Enabled {
				t.Fatal("disabled mod was not recorded as disabled")
			}
		case unnamed, truncated, wrongRoot:
			if s.Failed != 1 || len(m.Mods()) != 0 {
				t.Fatalf("invalid manifest changed the mod registry: %+v", s)
			}
		}
	})
}

func modSystems(m *ScriptManager) [7]eventSystem {
	return [7]eventSystem{m.Actions, m.TalkActions, m.MoveEvents, m.CreatureEvents, m.GlobalEvents, m.Spells, m.Weapons}
}

func checkModStacks(t *testing.T, m *ScriptManager) {
	t.Helper()
	if depth := m.deps.Stack.Depth(); depth != 0 {
		t.Fatalf("mod loading left %d Lua environments on the stack", depth)
	}
	for _, sys := range modSystems(m) {
		if top := sys.getInterface().State().GetTop(); top != 0 {
			t.Fatalf("mod loading left %d values on the %s Lua stack", top, sys.scriptBaseName())
		}
	}
}

func closeModVMs(m *ScriptManager) {
	for _, sys := range modSystems(m) {
		sys.getInterface().Close()
	}
}

func writeFile(t testing.TB, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCloseRaidVMReleasesStateAndTimers(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "order = 'base'")
	writeFixture(t, root, "raids/lib/01.lua", "std.clog('raid lib ran\\n')")
	scheduler := newFakeScheduler()
	var logs, stdout bytes.Buffer
	stack := luavm.NewEnvStack(&logs)
	d := &Deps{DataDir: root + "/", Stack: stack, Scheduler: scheduler}
	setTestPorts(d, newFakeHost(nil))
	d.Binder = NewBinder(BinderOptions{Stdout: &stdout, Clog: &logs, Cerr: &logs, Stack: stack})
	m := NewScriptManager(d)
	m.InitManager()
	t.Cleanup(m.CloseManager)
	t.Cleanup(m.CloseRaidVM)

	if m.RaidInterface() != nil {
		t.Fatal("VM of raid exists before the configuration")
	}
	src := datapack.RaidScriptSource{LibDir: root + "/raids/lib/", Buffer: "buffer"}
	if ok, warnings := m.ConfigureRaidScript(src); !ok || len(warnings) != 0 {
		t.Fatalf("configuration: %v %v\n%s", ok, warnings, &logs)
	}
	if !m.RunRaidScript(`held = { function() error('callback preso ao timer') end }
		addEvent(held[1], 60000, 'p1', {})
		addEvent(function(a) error('timer de raid rodou') end, 70000, 'p2')`) {
		t.Fatalf("addEvent in the raid VM: %s", &logs)
	}
	vm := m.RaidInterface()
	late := make([]func(), 0, 2)
	missing := false
	for _, id := range []uint64{1, 2} {
		fn := scheduler.pending[id]
		missing = missing || fn == nil
		late = append(late, fn)
	}

	if vm == nil {
		t.Fatal("the configuration did not create the VM of raid")
	}
	if vm.L == nil || len(vm.Timers) != 2 || len(scheduler.pending) != 2 || len(scheduler.stopped) != 0 || missing {
		t.Fatalf("control state: open=%v timers=%d pending=%d stopped=%v", vm.L != nil, len(vm.Timers),
			len(scheduler.pending), scheduler.stopped)
	}
	if got := strings.Count(logs.String(), "raid lib ran"); got != 1 {
		t.Fatalf("library of raid ran %d times before the shutdown", got)
	}

	m.CloseRaidVM()
	if m.RaidInterface() != nil {
		t.Fatal("CloseRaidVM kept the raid VM in the manager")
	}
	if vm.L != nil || len(vm.Timers) != 0 {
		t.Fatalf("the closed VM still holds state: L=%v timers=%d", vm.L, len(vm.Timers))
	}
	stopped := slices.Clone(scheduler.stopped)
	slices.Sort(stopped)
	if len(scheduler.pending) != 0 || !slices.Equal(stopped, []uint64{1, 2}) {
		t.Fatalf("timers in the scheduler after the close: pending=%d stopped=%v", len(scheduler.pending), scheduler.stopped)
	}
	if got := strings.Count(logs.String(), "raid lib ran"); got != 1 {
		t.Fatalf("shutdown ran again the library of raid: %d executions", got)
	}

	for _, fn := range late {
		fn()
	}
	if strings.Contains(logs.String(), "timer de raid rodou") || strings.Contains(logs.String(), "callback preso") {
		t.Fatalf("timer of raid ran after the close: %s", &logs)
	}

	before := logs.Len()
	m.CloseRaidVM()
	if logs.Len() != before || len(scheduler.stopped) != 2 {
		t.Fatalf("second CloseRaidVM changed anything: %q stopped=%v", logs.String()[before:], scheduler.stopped)
	}
}

func TestCloseEventSystemsAfterQueueDrain(t *testing.T) {
	f := newFixture(t)
	queue := dispatch.New(dispatch.Options{})
	scheduler := &eventCloseScheduler{queue: queue}
	setTestPorts(f.d, newFakeHost(nil))
	f.d.Scheduler = scheduler
	m := NewScriptManager(f.d)
	t.Cleanup(m.CloseCreatureAndGlobalEvents)
	f.write("data/creaturescripts/scripts/login.lua", "function onLogin(cid) return true end")
	f.write("data/creaturescripts/creaturescripts.xml", `<creaturescripts>
		<event name="login" type="login" script="login.lua"/>
	</creaturescripts>`)
	f.write("data/globalevents/scripts/events.lua", `
		function onThink(interval) end
		function onStartup() end
		function onTime(time) end
	`)
	f.write("data/globalevents/globalevents.xml", `<globalevents>
		<globalevent name="think" interval="50" script="events.lua"/>
		<globalevent name="server" type="startup" script="events.lua"/>
		<globalevent name="timer" time="10:00" script="events.lua"/>
	</globalevents>`)
	c, g := m.CreatureEvents, m.GlobalEvents
	if !c.LoadFromXml() || !g.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	retained := c.GetEventByName("login")
	if retained == nil || !retained.IsLoaded() {
		t.Fatal("creaturescript not registered")
	}
	oldState, oldThink := g.Interface().State(), g.thinkMap["think"]
	if !g.Reload() || g.Interface().State() == oldState || g.thinkMap["think"] == oldThink {
		t.Fatal("reload did not switch the state and the record of globalevents")
	}
	if think, server, timer := g.Counts(); think != 1 || server != 1 || timer != 1 {
		t.Fatalf("records before Close = %d, %d, %d", think, server, timer)
	}

	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	if !queue.Post(func() { close(entered); <-resume }) {
		t.Fatal("the queue refused the task that blocks it")
	}
	vms := []*luavm.Interface{c.Interface(), g.Interface()}
	for _, vm := range vms {
		if !vm.LoadBuffer(`
			delivered, future = 0, 0
			addEvent(function()
				delivered = delivered + 1
				addEvent(function() future = future + 1 end, 3600000)
			end, 50)
			addEvent(function() future = future + 1 end, 3600000)
		`) || len(vm.Timers) != 2 {
			t.Fatalf("%s: failure to the register timers: %s", vm.Name, f.log)
		}
	}
	if len(scheduler.added) != 4 || slices.Contains(scheduler.added, 0) {
		t.Fatalf("timers accepted before Shutdown = %v", scheduler.added)
	}
	futureIDs := []uint64{scheduler.added[1], scheduler.added[3]}

	done := make(chan struct{})
	go func() {
		defer close(done)
		queue.Run()
	}()
	defer func() {
		queue.Shutdown()
		release()
		<-done
	}()
	<-entered
	queue.Shutdown()
	release()
	<-done

	if len(scheduler.added) != 6 || scheduler.added[4] != 0 || scheduler.added[5] != 0 {
		t.Fatalf("schedules after Shutdown = %v, expected refused two", scheduler.added)
	}
	for _, id := range futureIDs {
		if queue.StopEvent(dispatch.EventID(id)) {
			t.Errorf("future timer %d remained in the scheduler after Shutdown", id)
		}
	}
	for _, vm := range vms {
		state := vm.State()
		if state == nil || state.GetGlobal("delivered") != lua.LNumber(1) || state.GetGlobal("future") != lua.LNumber(0) {
			t.Errorf("%s: expected one timer delivered and future no during the drain", vm.Name)
		}
	}

	for range 2 {
		m.CloseCreatureAndGlobalEvents()
		if len(c.Events()) != 0 || retained.IsLoaded() || retained.IsScripted() || retained.ScriptID() != 0 || retained.Interface() != nil {
			t.Error("Close kept references of the creaturescript")
		}
		if think, server, timer := g.Counts(); think != 0 || server != 0 || timer != 0 {
			t.Errorf("records after Close = %d, %d, %d", think, server, timer)
		}
		for _, vm := range vms {
			if vm.State() != nil || len(vm.Timers) != 0 {
				t.Errorf("%s: Close kept the state or the timers", vm.Name)
			}
		}
		slices.Sort(scheduler.stopped)
		if !slices.Equal(scheduler.stopped, futureIDs) {
			t.Errorf("cancellations = %v, expected one call for each future timer %v", scheduler.stopped, futureIDs)
		}
	}
}

func TestStackCountFloat32(t *testing.T) {
	for _, tc := range []struct {
		count uint32
		want  int32
	}{
		{99, 1}, {100, 1}, {101, 2},
		{16_777_301, 167_773}, {16_777_303, 167_774},
		{4_294_967_295, 42_949_672},
	} {
		if got := ceilDiv100(tc.count); got != tc.want {
			t.Errorf("stacks for %d units = %d, expected %d", tc.count, got, tc.want)
		}
	}
}

func TestLoadModsSummary(t *testing.T) {
	for _, tc := range []struct {
		name string
		mods []string
		want string
	}{
		{name: "empty", want: "> 0 mods were loaded.\n"},
		{name: "one loaded", mods: []string{`<mod name="First" enabled="yes"/>`}, want: "> 1 mods were loaded.\n"},
		{
			name: "several loaded",
			mods: []string{`<mod name="First" enabled="yes"/>`, `<mod name="Second" enabled="no"/>`},
			want: "> 2 mods were loaded (1 disabled).\n",
		},
		{name: "all failed", mods: []string{`<mod/>`, `<notmod/>`}, want: "> 0 mods were loaded (2 failed).\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			for i, mod := range tc.mods {
				f.write(fmt.Sprintf("mods/%d.xml", i), mod)
			}
			m := NewScriptManager(f.d)
			t.Cleanup(func() { closeModVMs(m) })
			if !m.LoadMods() || !m.modsLoaded {
				t.Fatal("LoadMods did not complete")
			}
			if log := f.takeLog(); !strings.HasSuffix(log, tc.want) {
				t.Errorf("log = %q, want suffix %q", log, tc.want)
			}
		})
	}
}

func TestLoadModsAcceptsBundledDirectory(t *testing.T) {
	f := newFixture(t)
	f.d.ModsDir = filepath.Join("..", "..", "mods") + "/"
	m := NewScriptManager(f.d)
	t.Cleanup(func() { closeModVMs(m) })
	if !m.LoadMods() {
		t.Fatalf("could not load bundled mods: %s", f.takeLog())
	}
	if s := m.ModStats(); s.Loaded != 1 || s.Disabled != 1 || s.Failed != 0 {
		t.Fatalf("want one disabled mod and no failures, got %+v: %s", s, f.takeLog())
	}
	if refs, err := datapack.ScanSQLTables(f.d.DataDir, f.d.ModsDir); err != nil || len(refs) != 0 {
		t.Fatalf("bundled mods have SQL references %v or a preflight scan error: %v", refs, err)
	}
}

func TestModFilenamePrecedence(t *testing.T) {
	f := newFixture(t)
	for i := 15; i >= 0; i-- {
		name := fmt.Sprintf("mod-%02d", i)
		f.write("mods/"+name+".xml", fmt.Sprintf(`<mod name=%q enabled="no"/>`, name))
	}

	dir, err := os.Open(f.d.ModsDir)
	if err != nil {
		t.Fatal(err)
	}
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil {
		t.Fatal(err)
	}
	var first, second string
	previous := ""
	for _, name := range names {
		if name == "scripts" {
			continue
		}
		if previous > name {
			first, second = previous, name
			break
		}
		previous = name
	}
	if first == "" {
		t.Skip("the iterator of this directory already delivers the files in lexical order")
	}

	f.write("mods/"+first, `<mod name="First" enabled="yes"><lib name="Shared">origin = "first"</lib></mod>`)
	f.write("mods/"+second, `<mod name="Second" enabled="yes"><config name="shared">origin = "second"</config></mod>`)
	m := NewScriptManager(f.d)
	if !m.LoadMods() {
		t.Fatal("LoadMods failed")
	}
	if got := m.Libs()["shared"]; got.First != first || got.Second != `origin = "first"` {
		t.Fatalf("iterator: %s before %s, shared lib = %+v", first, second, got)
	}
}

func TestUnlockedDatapackScripts(t *testing.T) {
	w := newTestWorld(t)
	foot := w.castCombatSpell(t, "utamo tempo san").combat.Params
	if len(foot.Conditions) != 3 || foot.Aggressive {
		t.Fatalf("swift foot: %+v", foot)
	}
	haste, pacified, exhaust := foot.Conditions[0], foot.Conditions[1], foot.Conditions[2]
	if haste.Type != conditionHaste || haste.Ticks != 10000 || haste.SpeedDelta != 0 || haste.MinA != 0.8 || haste.MinB != -72 ||
		pacified.Type != uint32(enums.ConditionPacified) || pacified.Ticks != 10000 ||
		exhaust.Type != uint32(enums.ConditionExhaust) || exhaust.SubID != 1 || exhaust.Ticks != 10000 {
		t.Errorf("swift foot: %+v / %+v / %+v", haste, pacified, exhaust)
	}
	shield := w.castCombatSpell(t, "utamo vita").combat.Params
	if len(shield.Conditions) != 1 || shield.Conditions[0].Type != uint32(enums.ConditionManaShield) || shield.Conditions[0].Ticks != 200000 {
		t.Errorf("magic shield: %+v", shield.Conditions)
	}

	item := w.host.CreateItem(2308, 3)
	if ret := w.hooks.UseItemEx(nil, item, position.NewEx(0xFFFF, 6, 0, 0), position.NewEx(104, 100, 7, 0), false, 0); ret != enums.RET_NOERROR {
		t.Fatalf("soulfire: %v, log: %s", ret, w.log.String())
	}
	fire := w.lastCombat(t).combat.Params
	if len(fire.Conditions) != 1 || fire.Type != enums.COMBAT_FIREDAMAGE || !fire.Conditions[0].Delayed ||
		fire.Conditions[0].Ticks != 20000 || len(fire.Conditions[0].Damage.List) != 10 ||
		fire.Conditions[0].Damage.List[0] != (items.DamageInterval{Interval: 2000, Value: -10}) {
		t.Errorf("soulfire: %+v %+v", fire.Conditions, fire.Conditions[0].Damage)
	}

	handle, target := new(world.Creature), w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(103, 100, 7)))
	w.host.wrapped = map[*world.Creature]*fakeUnit{handle: target}
	w.host.combats = nil
	w.log.Reset()
	w.hooks.OnUseWeapon(nil, w.hooks.Weapon(2545), handle, position.Position{})
	poison := w.lastCombat(t).combat
	if w.log.Len() != 0 || poison.Formula.Type != world.FORMULA_SKILL || !poison.Params.BlockedByArmor || poison.Params.Type != enums.COMBAT_EARTHDAMAGE ||
		len(poison.Params.Conditions) != 1 {
		t.Fatalf("poison arrow: %+v, log: %s", poison, w.log.String())
	}
	if c := poison.Params.Conditions[0]; c.Type != uint32(enums.ConditionPoison) || !c.Delayed || c.Ticks != 20000 ||
		len(c.Damage.List) != 10 || c.Damage.List[9] != (items.DamageInterval{Interval: 2000, Value: -1}) {
		t.Errorf("veneno of the arrow: %+v %+v", c, c.Damage)
	}

	L := w.m.Weapons.Interface().State()
	if err := L.DoString(`math.random = function() return 100 end`); err != nil {
		t.Fatal(err)
	}
	w.host.combats = nil
	w.hooks.OnUseWeapon(nil, w.hooks.Weapon(7366), handle, position.Position{})
	if len(w.host.combats) != 2 || w.log.Len() != 0 {
		t.Fatalf("viper star: %d combates, log: %s", len(w.host.combats), w.log.String())
	}
	xc := w.host.combats[1].combat.Params
	if xc.Type != enums.COMBAT_EARTHDAMAGE || len(xc.Conditions) != 1 || xc.Conditions[0].Ticks != 20000 ||
		len(xc.Conditions[0].Damage.List) != 10 || xc.Conditions[0].Damage.List[3] != (items.DamageInterval{Interval: 2000, Value: -2}) ||
		xc.Conditions[0].Damage.List[4] != (items.DamageInterval{Interval: 2000, Value: -1}) {
		t.Errorf("viper star poison condition: %+v", xc.Conditions)
	}
}
