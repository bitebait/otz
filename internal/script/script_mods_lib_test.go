// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func checkAuditPair(t *testing.T, calls []AuditCall, reg AuditRegistration, result any) {
	t.Helper()
	if len(calls) != 2 || calls[0].Phase != AuditEnter || calls[1].Phase != AuditExit ||
		calls[0].ID != calls[1].ID || calls[0].Registration != reg || calls[1].Registration != reg || calls[1].Result != result {
		t.Fatalf("registration pair %+v: %+v", reg, calls)
	}
}

func luaNamedError(name string) string { return name + ": lua function not implemented" }

var formerAssemblyFunctions = []string{
	"createCombatObject", "createCombatArea", "createConditionObject", "setCombatArea", "setCombatCondition",
	"setCombatParam", "setConditionParam", "addDamageCondition", "addOutfitCondition", "setCombatCallback",
	"setCombatFormula", "setConditionFormula",
}

func TestFormerAssemblyFunctionsArePorted(t *testing.T) {
	d, _ := realDeps(t)
	NewScriptManager(d)
	pending := map[string]bool{}
	for _, n := range d.Binder.Pending() {
		pending[n] = true
	}
	registered := map[string]bool{}
	for _, n := range luaGlobalNames {
		registered[n] = true
	}
	for _, n := range formerAssemblyFunctions {
		if !registered[n] {
			t.Errorf("%s is not registered in the original", n)
		}
		if pending[n] {
			t.Errorf("%s is still a stub and needs lenient loading", n)
		}
	}
}

func TestSkeletonsRaiseNamedErrorWhileLoading(t *testing.T) {
	f := newFixture(t)
	in := f.d.newInterface("Test Interface")
	if !in.InitState() {
		t.Fatal("InitState")
	}
	t.Cleanup(in.Close)

	bodies := []struct{ body, name string }{
		{"doPlayerAddItem(1, 2, 3)", "doPlayerAddItem"},
		{"db.query('x')", "db.query"},
		{"doCombat(1, 2, 3)", "doCombat"},
		{"getCreatureName(1)", "getCreatureName"},
	}
	for _, n := range formerAssemblyFunctions {
		bodies = append(bodies, struct{ body, name string }{n + "()", n})
	}
	for _, c := range bodies {
		if in.LoadBuffer(c.body) {
			t.Errorf("%q loaded, but no stub may use lenient loading", c.body)
		}
		if got := f.takeLog(); !strings.Contains(got, luaNamedError(c.name)) {
			t.Errorf("%q: log = %q", c.body, got)
		}
	}

	if !in.LoadBuffer("function onRun() return createCombatObject() end") {
		t.Fatal(in.LastError())
	}
	id := in.GetEvent("onRun")
	if !in.ReserveEnv() {
		t.Fatal("ReserveEnv")
	}
	in.Env().SetScriptID(id, in)
	in.PushFunction(id)
	if in.CallFunction(0) {
		t.Error("onRun should fail")
	}
	in.ReleaseEnv()
	f.wantLog(luaNamedError("createCombatObject"))
}

func TestDatapackLoadsWithoutScriptErrors(t *testing.T) {
	d, log := realDeps(t)
	m := NewScriptManager(d)
	if !m.LoadSystem() || !m.LoadMods() {
		t.Fatal("datapack failed to load")
	}

	failed := map[string]int{}
	for _, s := range scriptEventStats(m) {
		if s.stats.Loaded < s.stats.Nodes {
			failed[s.name] = s.stats.Nodes - s.stats.Loaded
		}
	}
	if !equalCounts(failed, map[string]int{}) {
		t.Errorf("scripts that fail to load:\n got  %s", fmtCounts(failed))
	}

	errs := map[string]int{}
	files := map[string]bool{}
	for _, line := range strings.Split(log.String(), "\n") {
		if i := strings.Index(line, ": lua function not implemented"); i >= 0 {
			name := line[:i]
			errs[name[strings.LastIndex(name, " ")+1:]]++
		}
		if i := strings.Index(line, "Cannot load script ("); i >= 0 {
			files[strings.TrimSuffix(line[i+len("Cannot load script ("):], ")")] = true
		}
		if strings.Contains(line, "without a Go port were called while loading") {
			t.Errorf("lenient loading warning returned: %q", line)
		}
	}
	if !equalCounts(errs, map[string]int{}) {
		t.Errorf("named errors during load:\n got  %s", fmtCounts(errs))
	}
	if len(files) != 0 {
		t.Errorf("script files that fail to load = %d, want 0", len(files))
	}
}

func equalCounts(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func fmtCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + strconv.Itoa(m[k]) + " ")
	}
	return b.String()
}

func realDeps(t testing.TB) (*Deps, *bytes.Buffer) {
	t.Helper()
	root := filepath.Join("..", "..", "reference", "3777")
	if _, err := os.Stat(filepath.Join(root, "data", "items", "items.otb")); err != nil {
		t.Skip("reference/3777 is missing")
	}
	data := filepath.Join(root, "data") + "/"
	cat, _, err := items.Load(data+"items/items.otb", data+"items/items.xml", items.Options{})
	if err != nil {
		t.Fatal(err)
	}
	voc, _, err := datapack.LoadVocations(data + "XML/vocations.xml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join(root, "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	stack := luavm.NewEnvStack(&log)
	return &Deps{
		DataDir:   data,
		ModsDir:   filepath.Join(root, "mods") + "/",
		Stack:     stack,
		Binder:    NewBinder(BinderOptions{Stdout: &log, Clog: &log, Cerr: &log, Stack: stack}),
		Items:     cat,
		Vocations: voc,
		Config:    cfg,
	}, &log
}

func matrixRows(t testing.TB, heading, header string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "compat", "MATRIX.md"))
	if err != nil {
		t.Skip("scripts/compat/MATRIX.md is missing")
	}
	matrix := strings.ReplaceAll(string(raw), "\r\n", "\n")
	_, section, ok := strings.Cut(matrix, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("MATRIX is missing section %q", heading)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	_, table, ok := strings.Cut(section, "\n"+header+"\n")
	if !ok {
		t.Fatalf("MATRIX section %q is missing table header %q", heading, header)
	}
	var rows [][]string
	for _, line := range strings.Split(table, "\n") {
		if !strings.HasPrefix(line, "|") {
			break
		}
		cols := strings.Split(line, "|")
		if len(cols) < 5 {
			t.Fatalf("MATRIX section %q has a malformed row %q", heading, line)
		}
		if !strings.HasPrefix(strings.TrimSpace(cols[1]), "---") {
			rows = append(rows, cols)
		}
	}
	return rows
}

func matrixEntries(t testing.TB) map[string]int {
	t.Helper()
	rows := matrixRows(t, "## XML families: files and entries", "| File/group | Files | Entries | Area | Status |")
	out := map[string]int{}
	for _, cols := range rows {
		key := strings.TrimSpace(cols[1])
		if !strings.HasPrefix(key, "data/") && !strings.HasPrefix(key, "mods/") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(cols[3]))
		if _, dup := out[key]; err == nil && !dup {
			out[key] = n
		}
	}
	return out
}

type namedEventStats struct {
	name  string
	stats EventStats
}

func scriptEventStats(m *ScriptManager) []namedEventStats {
	return []namedEventStats{
		{"actions", m.Actions.Stats()}, {"movements", m.MoveEvents.Stats()}, {"spells", m.Spells.Stats()},
		{"weapons", m.Weapons.Stats()}, {"talkactions", m.TalkActions.Stats()},
		{"creaturescripts", m.CreatureEvents.Stats()}, {"globalevents", m.GlobalEvents.Stats()},
	}
}

func TestRealDatapackMatchesMatrix(t *testing.T) {
	want := matrixEntries(t)
	d, log := realDeps(t)
	m := NewScriptManager(d)
	if !m.LoadSystem() {
		t.Fatalf("LoadSystem failed:\n%s", log.String())
	}

	for _, s := range scriptEventStats(m) {
		name, st := s.name, s.stats
		key := "data/" + name + "/" + name + ".xml"
		w, ok := want[key]
		if !ok {
			t.Errorf("%s: MATRIX has no row for %s", name, key)
			continue
		}
		t.Logf("%-16s MATRIX=%-4d nodes=%-4d configured=%-4d loaded=%-4d registered=%d", name, w, st.Nodes, st.Configured, st.Loaded, st.Registered)
		if st.Nodes != w || st.Configured != w || st.Loaded != w {
			t.Errorf("%s: MATRIX=%d, nodes=%d configured=%d loaded=%d", name, w, st.Nodes, st.Configured, st.Loaded)
		}
	}

	_, _, _, def := m.Actions.Counts()
	if !def {
		t.Error("the default action from actions.xml was not registered")
	}
	if r, i, c := m.Spells.Counts(); r != 33 || i != 97 || c != 42 {
		t.Errorf("registered spells: runes=%d instant=%d (conjure=%d); want 33/97/42", r, i, c)
	}
	if total, melee, dist, wand := m.Weapons.Count(); melee == 0 || dist == 0 || wand != 16 || total < 211 {
		t.Errorf("weapons: total=%d melee=%d distance=%d wand=%d", total, melee, dist, wand)
	}

	for _, line := range strings.Split(log.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[Warning - ScriptManager::loadSystem]") {
			continue
		}
		t.Errorf("unexpected line in the loader log: %q", line)
	}

	if !m.LoadMods() {
		t.Fatal("LoadMods")
	}
	ms := m.ModStats()
	t.Logf("mods: %+v", ms)
	if ms.Files != 6 || ms.Loaded != 6 || ms.Failed != 0 || ms.Disabled != 0 {
		t.Errorf("mods: %+v", ms)
	}
	entries := ms.Libs + ms.Unhandled["monster"] + ms.Unhandled["item"] + 1
	for _, n := range ms.Events {
		entries += n
	}
	if entries != want["mods/*.xml (mods)"] {
		t.Errorf("handled mod elements = %d, MATRIX lists %d", entries, want["mods/*.xml (mods)"])
	}
}

type fixture struct {
	t   *testing.T
	dir string
	d   *Deps
	log *bytes.Buffer
}

type fakeItems struct {
	types map[int32]*items.ItemType
	empty *items.ItemType
}

func (f *fakeItems) Get(id int32) *items.ItemType {
	if t, ok := f.types[id]; ok {
		return t
	}
	return f.empty
}

func (f *fakeItems) Element(id uint32) *items.ItemType { return f.types[int32(id)] }

func (f *fakeItems) Size() int { return 100 }

type fakeVocations struct{}

func (fakeVocations) ParseVocationNode(n *tools.XMLNode, vocMap map[int32]bool, names *[]string, warn func(string)) (string, bool) {
	if n.Name != "vocation" {
		return "", true
	}
	id := int32(-1)
	str := ""
	if v, ok := n.ReadString("name"); ok {
		str = tools.AsLowerCaseString(v)
		switch tools.AsLowerCaseString(v) {
		case "knight":
			id = 4
		case "paladin":
			id = 3
		default:
			return "Wrong vocation name: " + v, false
		}
	} else if v, ok := n.ReadString("id"); ok {
		str = map[string]string{"4": "knight", "3": "paladin"}[v]
		if str == "" {
			return "Wrong vocation id: " + v, false
		}
		id = tools.Atoi(v)
	}
	if id != -1 {
		vocMap[id] = true
		if id == 3 {
			vocMap[7] = true
		}
		if s, ok := n.ReadString("showInDescription"); !ok || tools.BooleanString(s) {
			*names = append(*names, str)
		}
	}
	return "", true
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, dir: dir, log: &bytes.Buffer{}}
	for _, sub := range []string{"data/lib", "mods/scripts"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, sys := range []string{"actions", "movements", "talkactions", "creaturescripts", "globalevents", "spells", "weapons"} {
		if err := os.MkdirAll(filepath.Join(dir, "data", sys, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stack := luavm.NewEnvStack(f.log)
	f.d = &Deps{
		DataDir:   filepath.Join(dir, "data") + "/",
		ModsDir:   filepath.Join(dir, "mods") + "/",
		Stack:     stack,
		Binder:    NewBinder(BinderOptions{Stack: stack, Stdout: f.log, Clog: f.log, Cerr: f.log}),
		Vocations: fakeVocations{},
		Items: &fakeItems{
			types: map[int32]*items.ItemType{},
			empty: &items.ItemType{},
		},
	}
	return f
}

func (f *fixture) item(id uint16) *items.ItemType {
	t := &items.ItemType{ID: id}
	f.d.Items.(*fakeItems).types[int32(id)] = t
	return t
}

func (f *fixture) write(rel, content string) {
	f.t.Helper()
	path := filepath.Join(f.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) takeLog() string {
	s := f.log.String()
	f.log.Reset()
	return s
}

func (f *fixture) wantLog(substrs ...string) {
	f.t.Helper()
	got := f.takeLog()
	for _, s := range substrs {
		if !strings.Contains(got, s) {
			f.t.Errorf("log missing %q:\n%s", s, got)
		}
	}
}

func TestParseEventNodeScriptSources(t *testing.T) {
	f := newFixture(t)
	f.write("data/actions/scripts/a.lua", onUse)
	f.write("data/actions/actions.xml", `<actions>
	<action itemid="1" event="script"><![CDATA[return true -- long enough to load]]></action>
	<action itemid="2" event="script"><![CDATA[x]]></action>
	<action itemid="3" event="buffer" value="return false"/>
	<action itemid="4" event="buffer"><![CDATA[return true]]></action>
	<action itemid="5" buffer="return 5"/>
	<action itemid="6" buffer="cdata"><![CDATA[return 6]]></action>
	<action itemid="7" event="function" value="decreaseitemid"/>
	<action itemid="8" event="weird" value="x"/>
	<action itemid="9"/>
</actions>`)
	a := NewActions(f.d)
	a.LoadFromXml()
	for _, tc := range []struct {
		id     uint16
		mode   eventScript
		buffer string
	}{
		{1, eventScriptTrue, ""},
		{3, eventScriptBuffer, ""},
		{4, eventScriptBuffer, ""},
		{5, eventScriptBuffer, "return 5"},
		{6, eventScriptBuffer, "return 6"},
		{7, eventScriptFalse, ""},
	} {
		x := a.ByItemID(tc.id)
		if x == nil {
			t.Errorf("action %d was not registered", tc.id)
			continue
		}
		if x.scripted != tc.mode {
			t.Errorf("action %d: scripted=%d, want %d", tc.id, x.scripted, tc.mode)
		}
		if tc.buffer != "" && x.ScriptData() != tc.buffer {
			t.Errorf("action %d: buffer=%q, want %q", tc.id, x.ScriptData(), tc.buffer)
		}
	}
	if a.ByItemID(2) != nil {
		t.Error("action 2 (body 'script') should fail to load")
	}
	if !strings.Contains(f.takeLog(), "[Warning - Event::loadScript] Cannot load script (script)") {
		t.Error("missing warning that the 'script' source failed to load")
	}
	if a.ByItemID(8) != nil || a.ByItemID(9) != nil {
		t.Error("an unknown event or empty node should not register")
	}
}

func TestMods(t *testing.T) {
	f := newFixture(t)
	f.write("mods/scripts/s.lua", onUse)
	f.write("mods/a.xml", `<mod name="Alpha" enabled="yes" author="Ann" version="1" contact="x">
	<description>
		Long description text here
	</description>
	<config name="Cfg"><![CDATA[ config = {x = 1} ]]></config>
	<lib name="Cfg2"><![CDATA[ x = 2 ]]></lib>
	<lib name="cfg"><![CDATA[ x = 3 ]]></lib>
	<lib><![CDATA[ x = 3 ]]></lib>
	<action itemid="9" script="s.lua"/>
	<quest name="q"/>
	<monster name="M" file="m.xml"/>
	<item id="9" name="x"/>
	<talkaction words="!m"><![CDATA[ return true ]]></talkaction>
</mod>`)
	f.write("mods/b.xml", `<mod name="Beta" enabled="no"><action itemid="10" script="s.lua"/></mod>`)
	f.write("mods/c.xml", `<mod name="Gamma"><action itemid="11" script="s.lua"/></mod>`)
	f.write("mods/d.xml", `<mod enabled="yes"/>`)
	f.write("mods/e.xml", `<notmod name="E"/>`)
	f.write("mods/f.xml", `<mod name="F"`)
	f.write("mods/readme.txt", "not xml")
	f.write("mods/sub.xml/inner.txt", "dir named .xml is processed as a mod")
	f.write("mods/otherdir/x.xml", "ignored: directory without .xml suffix")

	m := NewScriptManager(f.d)
	var gotQuests, gotMonsters, gotItems []string
	m.Handlers.Quest = func(p *tools.XMLNode, modsLoaded bool) { gotQuests = append(gotQuests, p.Name) }
	m.Handlers.Monster = func(file, name string) { gotMonsters = append(gotMonsters, file+"|"+name) }
	m.Handlers.Item = func(p *tools.XMLNode, id int32) { gotItems = append(gotItems, p.Name) }
	m.Actions.LoadFromXml()
	f.takeLog()
	if !m.LoadMods() {
		t.Fatal("LoadMods")
	}
	log := f.takeLog()
	segment := func(name string) string {
		start := strings.Index(log, "> Loading "+name+"...")
		if start < 0 {
			t.Errorf("log missing the line for %s:\n%s", name, log)
			return ""
		}
		rest := log[start+1:]
		if end := strings.Index(rest, "> Loading "); end >= 0 {
			rest = rest[:end]
		}
		return rest
	}
	for name, want := range map[string]string{
		"a.xml": " done.", "b.xml": " done, but disabled.", "c.xml": " done, but disabled.", "d.xml": " failed!",
		"e.xml": " failed!", "f.xml": " failed!", "readme.txt": " failed!", "sub.xml": " failed!",
	} {
		if seg := segment(name); !strings.Contains(seg, want) {
			t.Errorf("%s: expected %q in %q", name, want, seg)
		}
	}
	for _, want := range []string{
		"> 3 mods were loaded (2 disabled) (5 failed).",
		"[Warning - ScriptManager::loadFromXml] Empty name in mod ",
		"[Error - ScriptManager::loadFromXml] Malformed mod ",
		"[Warning - ScriptManager::loadFromXml] Duplicated lib in mod cfg, previously declared in a.xml",
		"[Warning - ScriptManager::loadFromXml] Lib without name in mod ",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log missing %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "otherdir") {
		t.Errorf("directory without .xml files should be skipped:\n%s", log)
	}
	if a := m.Actions.ByItemID(9); a == nil || a.scripted != eventScriptTrue {
		t.Errorf("action from the mod: %+v", a)
	}
	if m.Actions.ByItemID(10) != nil || m.Actions.ByItemID(11) != nil {
		t.Error("disabled mod should not load events")
	}
	if ta := m.TalkActions.ByWords("!m"); ta == nil || ta.scripted != eventScriptBuffer {
		t.Errorf("talk action in a buffer: %+v", ta)
	}
	if strings.Join(gotQuests, ",") != "quest" || len(gotMonsters) != 1 || !strings.HasSuffix(gotMonsters[0], "monster/m.xml|M") || len(gotItems) != 1 {
		t.Errorf("handlers: quests=%v monsters=%v items=%v", gotQuests, gotMonsters, gotItems)
	}
	libs := m.Libs()
	if len(libs) != 2 || libs["cfg"].First != "a.xml" || !strings.Contains(libs["cfg"].Second, "config = {x = 1}") || libs["cfg2"].Second == "" {
		t.Errorf("libs: %+v", libs)
	}
	var names []string
	for _, mod := range m.Mods() {
		names = append(names, mod.Name)
	}
	if got := strings.Join(names, ","); got != "Gamma,no,yes" {
		t.Errorf("mod map keys = %q (the original stores the enabled value as the key)", got)
	}
	st := m.ModStats()
	if st.Files != 8 || st.Loaded != 3 || st.Failed != 5 || st.Disabled != 2 {
		t.Errorf("stats: %+v", st)
	}
	if !m.ReloadMods() {
		t.Fatal("ReloadMods")
	}
	if a := m.Actions.ByItemID(9); a == nil {
		t.Error("action from the mod is missing after ReloadMods")
	}
}

func TestCallBackWithoutInterface(t *testing.T) {
	var got string
	cb := CallBack{Log: func(s string) { got += s }}
	if cb.LoadCallBack(nil, "onX") || cb.Loaded() {
		t.Error("load should fail without an interface")
	}
	if got != "Failure: [CallBack::loadCallBack] m_interface == NULL\n" {
		t.Errorf("log = %q", got)
	}
}

func TestBaseEventsXMLErrorLine(t *testing.T) {
	f := newFixture(t)
	f.write("data/actions/actions.xml", "<actions>\n<action>\n</actions>\n")
	a := NewActions(f.d)
	if a.LoadFromXml() {
		t.Fatal("loaded malformed XML")
	}
	got := f.takeLog()
	lines := strings.Split(got, "\n")
	if len(lines) < 5 || lines[0] != "[Warning - BaseEvents::loadFromXml] Cannot load actions/lib/" ||
		lines[1] != "[Warning - BaseEvents::loadFromXml] Cannot open actions.xml file." ||
		!strings.HasPrefix(lines[2], "Line: 3, Info: ") || lines[3] != "" || strings.Contains(lines[2], "actions.xml") {
		t.Errorf("log = %q", got)
	}

	f2 := newFixture(t)
	a = NewActions(f2.d)
	if a.LoadFromXml() {
		t.Fatal("loaded a missing actions.xml")
	}
	got = f2.takeLog()
	path := f2.d.DataDir + "actions/actions.xml"
	if !strings.Contains(got, "Cannot open actions.xml file.\nInfo: ") || !strings.Contains(got, "failed to load external entity \""+path+"\"\n\n") {
		t.Errorf("log = %q", got)
	}
}

type fakeUnit struct {
	id                             uint32
	name                           string
	pos                            position.Position
	removed                        bool
	loggingOut                     bool
	noMove                         bool
	food                           int32
	feeds                          []int32
	level, vocation, town, groupID uint32
	notPushable                    bool
	pzLocked                       bool
	cancels                        []string
	cancelCodes                    []enums.ReturnValue
	monster                        bool
	skull                          enums.Skulls
	storage                        map[uint32]string
	textStorage                    map[persist.StorageKey]string
	events                         []string
	conds                          map[[2]uint32]bool
	condSlots                      map[[3]int64]bool

	isPlayer       bool
	guid           uint32
	access         uint16
	flags          map[enums.PlayerFlags]bool
	customFlags    map[enums.PlayerCustomFlags]bool
	sex            uint16
	accountManager uint8
	lastLogin      int64
	idleTime       uint32
	skullEnd       int64
	skullEndSet    []skullSet

	loss    map[enums.LossTypes]uint32
	texts   []sentText
	outfits int
	kicks   []bool
	items   []*world.Item

	combatFake
	unit4b
	unit5
	progressionFake
	profileFake
	progress31
}

type skullSet struct {
	t     int64
	skull enums.Skulls
}

type sentText struct {
	class enums.MessageClasses
	text  string
}

func newFakePlayer(id uint32, name string, pos position.Position) *fakeUnit {
	return &fakeUnit{
		id: id, name: name, pos: pos, isPlayer: true, guid: id & 0xFFFF,
		storage: map[uint32]string{}, conds: map[[2]uint32]bool{},
		flags: map[enums.PlayerFlags]bool{}, customFlags: map[enums.PlayerCustomFlags]bool{},
		loss: map[enums.LossTypes]uint32{},
	}
}

func (u *fakeUnit) ID() uint32 { return u.id }

func (u *fakeUnit) Name() string { return u.name }

func (u *fakeUnit) IsRemoved() bool { return u.removed }

func (u *fakeUnit) LoggingOut() bool { return u.loggingOut }

func (u *fakeUnit) Position() position.Position { return u.pos }

func (u *fakeUnit) StackPos() uint32 { return 1 }

func (u *fakeUnit) IsMonster() bool { return u.monster }

func (u *fakeUnit) NoMove() bool { return u.noMove }

func (u *fakeUnit) SetNoMove(v bool) { u.noMove = v }

func (u *fakeUnit) Skull() enums.Skulls { return u.skull }

func (u *fakeUnit) SkullType(t Creature) enums.Skulls {
	return t.Skull()
}

func (u *fakeUnit) Storage(key uint32) (string, bool) {
	v, ok := u.storage[key]
	return v, ok
}

func (u *fakeUnit) SetStorage(key uint32, value string) bool {
	if u.storage == nil {
		u.storage = make(map[uint32]string)
	}
	u.storage[key] = value
	return true
}

func (u *fakeUnit) EraseStorage(key uint32) { delete(u.storage, key) }

func (u *fakeUnit) StorageByKey(key persist.StorageKey) (string, bool) {
	if number, ok := key.Uint32(); ok {
		return u.Storage(number)
	}
	v, ok := u.textStorage[key]
	return v, ok
}

func (u *fakeUnit) SetStorageByKey(key persist.StorageKey, value string) bool {
	if number, ok := key.Uint32(); ok {
		return u.SetStorage(number, value)
	}
	if u.textStorage == nil {
		u.textStorage = make(map[persist.StorageKey]string)
	}
	u.textStorage[key] = value
	return true
}

func (u *fakeUnit) EraseStorageByKey(key persist.StorageKey) {
	if number, ok := key.Uint32(); ok {
		u.EraseStorage(number)
		return
	}
	delete(u.textStorage, key)
}

func (u *fakeUnit) Events() []string { return append([]string(nil), u.events...) }

func (u *fakeUnit) RegisterEvent(name string) bool {
	for _, n := range u.events {
		if n == name {
			return false
		}
	}
	u.events = append(u.events, name)
	return true
}

func (u *fakeUnit) HasCondition(condition, subID uint32) bool {
	return u.conds[[2]uint32{condition, subID}]
}

func (u *fakeUnit) HasConditionSlot(condition, subID uint32, id int32) bool {
	if u.condSlots != nil {
		return u.condSlots[[3]int64{int64(condition), int64(subID), int64(id)}]
	}
	return id == -1 && u.HasCondition(condition, subID)
}

func (u *fakeUnit) AsPlayer() Player {
	if u.isPlayer {
		return u
	}
	return nil
}

func (u *fakeUnit) GUID() uint32 { return u.guid }

func (u *fakeUnit) Access() uint16 { return u.access }

func (u *fakeUnit) HasFlag(f enums.PlayerFlags) bool { return u.flags[f] }

func (u *fakeUnit) HasCustomFlag(f enums.PlayerCustomFlags) bool { return u.customFlags[f] }

func (u *fakeUnit) Sex(full bool) uint16 {
	if full {
		return u.sex
	}
	return u.sex % 2
}

func (u *fakeUnit) IsAccountManager() bool { return u.accountManager != 0 }

func (u *fakeUnit) AccountManager() uint8 { return u.accountManager }

func (u *fakeUnit) LastLogin() int64 { return u.lastLogin }

func (u *fakeUnit) IdleTime() uint32 { return u.idleTime }

func (u *fakeUnit) SetIdleTime(a uint32) { u.idleTime = a }

func (u *fakeUnit) SkullEnd() int64 { return u.skullEnd }

func (u *fakeUnit) SetSkullEnd(t int64, login bool, skull enums.Skulls) {
	u.skullEndSet = append(u.skullEndSet, skullSet{t, skull})
	u.skullEnd = t
}

func (u *fakeUnit) SetLossPercent(kind enums.LossTypes, percent uint32) { u.loss[kind] = percent }

func (u *fakeUnit) SendTextMessage(class enums.MessageClasses, text string) {
	u.texts = append(u.texts, sentText{class, text})
}

func (u *fakeUnit) SendOutfitWindow() { u.outfits++ }

func (u *fakeUnit) IsPzLocked() bool { return u.pzLocked }

func (u *fakeUnit) Food() int32 { return u.food }

func (u *fakeUnit) Feed(food int32) { u.feeds = append(u.feeds, food) }

func (u *fakeUnit) Level() uint32 { return u.level }

func (u *fakeUnit) VocationID() uint32 { return u.vocation }

func (u *fakeUnit) Town() uint32 { return u.town }

func (u *fakeUnit) GroupID() uint32 { return u.groupID }

func (u *fakeUnit) IsPushable() bool { return !u.notPushable }

func (u *fakeUnit) SendCancel(text string) {
	u.cancels = append(u.cancels, text)
}

func (u *fakeUnit) SendCancelMessage(rv enums.ReturnValue) {
	u.cancelCodes = append(u.cancelCodes, rv)
}

func (u *fakeUnit) Kick(displayEffect, forceLogout bool) {
	u.kicks = append(u.kicks, forceLogout)
}

type effectCall struct {
	pos    position.Position
	effect uint8
	to     Creature
}

type fakeHost struct {
	combatHostFake
	testNPCHost
	g            *world.Game
	units        map[uint32]*fakeUnit
	current      *fakeUnit
	effects      []effectCall
	removed      []uint32
	added        []addedItem
	owners       map[*world.Item]*fakeUnit
	wrapped      map[*world.Creature]*fakeUnit
	players      map[*world.Player]*fakeUnit
	tileQueryAdd func(position.Position, *world.Item, Creature, uint32) enums.ReturnValue
	moveCreature func(Creature, position.Direction, uint32) enums.ReturnValue

	refuseSpell, refuseSpeech, refuseCombat bool
	spellCalls                              []string
	rules                                   []world.SpellRules
	postRules                               []world.SpellRules
	spoken                                  []spellSpeech
	combats                                 []combatCall
	hit                                     []uint32

	refuseRune, refuseConjure, refuseEquip bool
	targetID                               uint32
	useRet                                 enums.ReturnValue
	thingAt                                func(pid uint32, pos position.Position, stackpos int32) (*world.Item, Creature)
	transforms                             []transformCall
	decays                                 []*world.Item
	removals                               []removalCall
	teleports                              []teleportCall
	equips                                 []equipCall
	steps                                  []stepCall
	runes                                  []runeCall
	conjures                               []conjureCall
	transformHook                          func(it *world.Item, id uint16, count int32) *world.Item

	conditions  []conditionCall
	removals4   []conditionRemoval
	createItem  func(id uint16, count uint32, pos position.Position) (*world.Item, world.CreateItemResult)
	createCalls []createCall
	relocations []relocation
	spoken4     []sayCall
	sayResult   bool
	temples     map[uint32]position.Position
	mail        func(Creature, string, uint32, *world.Item) bool
	depotItems  func(Player, uint32) (uint32, bool)

	host4b
	host5
	calls31
}

type conditionCall struct {
	cid  uint32
	spec world.ConditionSpec
}

type conditionRemoval struct{ cid, typ, subID uint32 }

type createCall struct {
	id    uint16
	count uint32
	pos   position.Position
}

type relocation struct {
	from, to             position.Position
	creatures, unmovable bool
}

type sayCall struct {
	cid      uint32
	class    enums.SpeakClasses
	text     string
	ghost    bool
	targetID uint32
	pos      *position.Position
}

type transformCall struct {
	item  *world.Item
	id    uint16
	count int32
}

type removalCall struct {
	item  *world.Item
	count int32
}

type teleportCall struct {
	creature               uint32
	item                   *world.Item
	to                     position.Position
	pushMove, fullTeleport bool
}

type equipCall struct {
	deequip bool
	pid     uint32
	item    *world.Item
	slot    world.Slot
	flag    bool
	req     world.WieldReq
}

type stepCall struct {
	creature   uint32
	field      *world.Item
	purposeful bool
}

type runeCall struct {
	pid   uint32
	rules world.SpellRules
	to    position.Position
}

type conjureCall struct {
	pid   uint32
	rules world.SpellRules
	spec  world.ConjureSpec
}

type spellSpeech struct {
	id    uint32
	class enums.SpeakClasses
	text  string
	pos   *position.Position
}

type combatCall struct {
	op             string
	caster, target uint32
	combat         world.Combat
	variant        world.CombatVariant
	pos            position.Position
	area           *world.CombatArea
	min, max       int32
	params         world.CombatParams
}

type addedItem struct {
	id    uint16
	count uint16
	slot  world.Slot
	drop  bool
}

func newFakeHost(cat *items.Catalog) *fakeHost {
	return &fakeHost{g: world.NewGame(cat, nil), units: map[uint32]*fakeUnit{}, owners: map[*world.Item]*fakeUnit{}, useRet: enums.RET_NOERROR}
}

func (h *fakeHost) add(u *fakeUnit) *fakeUnit {
	h.units[u.id] = u
	if h.current == nil {
		h.current = u
	}
	return u
}

func (h *fakeHost) WrapCreature(c *world.Creature) Creature {
	if u := h.wrapped[c]; u != nil {
		return u
	}
	return h.current
}

func (h *fakeHost) WrapPlayer(p *world.Player) Player {
	if u := h.players[p]; u != nil {
		return u
	}
	return h.current
}

func (h *fakeHost) PlayerMail(actor Creature, name string, townID uint32, item *world.Item) bool {
	return h.mail != nil && h.mail(actor, name, townID, item)
}

func (h *fakeHost) PlayerDepotItems(p Player, depotID uint32) (uint32, bool) {
	if h.depotItems == nil {
		return 0, false
	}
	return h.depotItems(p, depotID)
}

func (h *fakeHost) CheckSelfSpell(_ uint32, rules world.SpellRules) bool {
	h.spellCalls = append(h.spellCalls, "check")
	h.rules = append(h.rules, rules)
	return !h.refuseSpell
}

func (h *fakeHost) PostSpell(_ uint32, rules world.SpellRules) {
	h.spellCalls = append(h.spellCalls, "post")
	h.postRules = append(h.postRules, rules)
}

func (h *fakeHost) SaySpell(id uint32, class enums.SpeakClasses, text string, pos *position.Position) bool {
	h.spellCalls = append(h.spellCalls, "say")
	h.spoken = append(h.spoken, spellSpeech{id, class, text, pos})
	return !h.refuseSpeech
}

func (h *fakeHost) CheckPositionSpell(pid uint32, rules world.SpellRules) (position.Position, bool) {
	h.spellCalls = append(h.spellCalls, "checkpos")
	h.rules = append(h.rules, rules)
	pos := h.units[pid].pos
	if rules.NeedDirection {
		pos.Y--
	}
	return pos, !h.refuseSpell
}

func (h *fakeHost) DoCombat(caster uint32, c *world.Combat, v world.CombatVariant) bool {
	h.spellCalls = append(h.spellCalls, "combat")
	h.combats = append(h.combats, combatCall{op: "combat", caster: caster, target: v.Number, combat: *c, variant: v})
	var target uint32
	switch v.Kind {
	case world.VARIANT_NUMBER:
		if h.units[caster] == nil || h.units[v.Number] == nil {
			return false
		}
		target = v.Number
	case world.VARIANT_STRING:
		for _, u := range h.units {
			if u.isPlayer && strings.EqualFold(u.name, v.Text) {
				target = u.id
			}
		}
		if h.units[caster] == nil || target == 0 {
			return false
		}
	}
	if h.refuseCombat {
		return false
	}
	if target != 0 {
		h.hit = append(h.hit, target)
	}
	return true
}

func (h *fakeHost) CombatHealth(caster, target uint32, min, max int32, p world.CombatParams) bool {
	h.combats = append(h.combats, combatCall{op: "health", caster: caster, target: target, min: min, max: max, params: p})
	return true
}

func (h *fakeHost) CombatAreaHealth(caster uint32, pos position.Position, a *world.CombatArea, min, max int32, p world.CombatParams) bool {
	h.combats = append(h.combats, combatCall{op: "areaHealth", caster: caster, pos: pos, area: a, min: min, max: max, params: p})
	return true
}

func (h *fakeHost) CombatMana(caster, target uint32, min, max int32, p world.CombatParams) bool {
	h.combats = append(h.combats, combatCall{op: "mana", caster: caster, target: target, min: min, max: max, params: p})
	return true
}

func (h *fakeHost) CombatAreaMana(caster uint32, pos position.Position, a *world.CombatArea, min, max int32, p world.CombatParams) bool {
	h.combats = append(h.combats, combatCall{op: "areaMana", caster: caster, pos: pos, area: a, min: min, max: max, params: p})
	return true
}

func (h *fakeHost) CreatureByID(id uint32) Creature {
	if u := h.units[id]; u != nil {
		return u
	}
	return nil
}

func (h *fakeHost) Tile(pos position.Position) *world.Tile { return h.g.Map.TileAt(pos) }

func (h *fakeHost) AddMagicEffect(pos position.Position, effect uint8, to Creature) {
	h.effects = append(h.effects, effectCall{pos, effect, to})
}

func (h *fakeHost) RemoveCreature(c Creature) {
	h.removed = append(h.removed, c.ID())
	h.units[c.ID()].removed = true
}

func (h *fakeHost) ItemOwner(item *world.Item) Player {
	if u := h.owners[item]; u != nil {
		return u
	}
	return nil
}

func (h *fakeHost) OnlinePlayers() []Player {
	var out []Player
	for _, u := range h.units {
		if u.isPlayer && !u.removed {
			out = append(out, u)
		}
	}
	return out
}

func (h *fakeHost) CreateItem(id, count uint16) *world.Item { return h.g.CreateItem(id, count) }

func (h *fakeHost) AddPlayerItem(p Player, item *world.Item, canDropOnMap bool, slot world.Slot) (enums.ReturnValue, bool) {
	u := p.(*fakeUnit)
	u.items = append(u.items, item)
	h.owners[item] = u
	h.added = append(h.added, addedItem{item.ID, item.ItemCount(), slot, canDropOnMap})
	if t := h.g.Map.TileAt(u.pos); t != nil {
		t.InternalAddItem(item)
	}
	return enums.RET_NOERROR, true
}

func (h *fakeHost) AddContainerItem(container, item *world.Item) (enums.ReturnValue, bool) {
	container.AddItem(item)
	return enums.RET_NOERROR, true
}

func (h *fakeHost) CheckSpell(_ uint32, rules world.SpellRules) bool {
	h.spellCalls = append(h.spellCalls, "checkspell")
	h.rules = append(h.rules, rules)
	return !h.refuseSpell
}

func (h *fakeHost) CheckRuneSpell(pid uint32, rules world.SpellRules, to position.Position) bool {
	h.spellCalls = append(h.spellCalls, "checkrune")
	h.runes = append(h.runes, runeCall{pid, rules, to})
	return !h.refuseRune
}

func (h *fakeHost) ConjureItem(pid uint32, rules world.SpellRules, spec world.ConjureSpec) bool {
	h.spellCalls = append(h.spellCalls, "conjure")
	h.conjures = append(h.conjures, conjureCall{pid, rules, spec})
	return !h.refuseConjure
}

func (h *fakeHost) CheckInstantTarget(_ uint32, rules world.SpellRules, param string, hasParam, allowDirection bool) (uint32, bool) {
	h.instantTarget = instantTargetCall{param, hasParam, allowDirection}
	h.spellCalls = append(h.spellCalls, "checktarget")
	h.rules = append(h.rules, rules)
	return h.targetID, !h.refuseSpell && (h.targetID != 0 || allowDirection)
}

func (h *fakeHost) CanUse(uint32, position.Position) enums.ReturnValue {
	h.spellCalls = append(h.spellCalls, "canuse")
	return h.useRet
}

func (h *fakeHost) CanUseFar(_ uint32, _ position.Position, sight bool) enums.ReturnValue {
	h.spellCalls = append(h.spellCalls, "canusefar:"+strconv.FormatBool(sight))
	return h.useRet
}

func (h *fakeHost) TransformItem(it *world.Item, id uint16, count int32) *world.Item {
	h.transforms = append(h.transforms, transformCall{it, id, count})
	if h.transformHook != nil {
		return h.transformHook(it, id, count)
	}
	return it
}

func (h *fakeHost) StartDecay(it *world.Item) { h.decays = append(h.decays, it) }

func (h *fakeHost) RemoveItem(it *world.Item, count int32) enums.ReturnValue {
	h.removals = append(h.removals, removalCall{it, count})
	return enums.RET_NOERROR
}

func (h *fakeHost) TeleportThing(creature uint32, it *world.Item, to position.Position, pushMove, fullTeleport bool) enums.ReturnValue {
	h.teleports = append(h.teleports, teleportCall{creature, it, to, pushMove, fullTeleport})
	return enums.RET_NOERROR
}

func (h *fakeHost) InternalGetThing(pid uint32, pos position.Position, stackpos int32) (*world.Item, Creature) {
	if h.thingAt != nil {
		return h.thingAt(pid, pos, stackpos)
	}
	return nil, nil
}

func (h *fakeHost) EquipItem(pid uint32, it *world.Item, slot world.Slot, isCheck bool, w world.WieldReq) bool {
	h.equips = append(h.equips, equipCall{false, pid, it, slot, isCheck, w})
	return !h.refuseEquip
}

func (h *fakeHost) DeEquipItem(pid uint32, it *world.Item, slot world.Slot, isRemoval bool) bool {
	h.equips = append(h.equips, equipCall{true, pid, it, slot, isRemoval, world.WieldReq{}})
	return !h.refuseEquip
}

func (h *fakeHost) StepInField(creature uint32, field *world.Item, purposeful bool) {
	h.steps = append(h.steps, stepCall{creature, field, purposeful})
}

func (h *fakeHost) ApplyCondition(cid uint32, spec world.ConditionSpec) bool {
	h.conditions = append(h.conditions, conditionCall{cid, spec})
	return h.units[cid] != nil
}

func (h *fakeHost) RemoveCondition(cid, typ, subID uint32) bool {
	h.removals4 = append(h.removals4, conditionRemoval{cid, typ, subID})
	if u := h.units[cid]; u != nil && typ == conditionOutfit {
		delete(u.conds, [2]uint32{typ, subID})
	}
	return h.units[cid] != nil
}

func (h *fakeHost) CreateItemAt(id uint16, count uint32, pos position.Position) (*world.Item, world.CreateItemResult) {
	h.createCalls = append(h.createCalls, createCall{id, count, pos})
	if h.createItem != nil {
		return h.createItem(id, count, pos)
	}
	return nil, world.CreateItemMissingTile
}

func (h *fakeHost) Relocate(from, to position.Position, creatures, unmovable bool) bool {
	h.relocations = append(h.relocations, relocation{from, to, creatures, unmovable})
	return true
}

func (h *fakeHost) SayAt(cid uint32, class enums.SpeakClasses, text string, ghost bool, targetID uint32, pos *position.Position) bool {
	var copied *position.Position
	if pos != nil {
		c := *pos
		copied = &c
	}
	h.spoken4 = append(h.spoken4, sayCall{cid, class, text, ghost, targetID, copied})
	return h.sayResult
}

func (h *fakeHost) Temple(townID uint32) (position.Position, bool) {
	pos, ok := h.temples[townID]
	return pos, ok
}

func (h *fakeHost) HouseByID(id uint32) *world.House { return h.g.HouseByID(id) }

var (
	_ testHost = (*fakeHost)(nil)
	_ Player   = (*fakeUnit)(nil)
)

type testNPCHost interface {
	NPCControlHost
	NPCCommerceHost
	NPCPlayerServicesHost
}

type testHost interface {
	MonsterHost
	WorldAdminHost
	EntityLookupHost
	MapHost
	WorldItemsHost
	CreatureAppearanceHost
	EffectsHost
	SpellHost
	CombatHost
	HousingHost
	PlayerDirectoryHost
	PlayerEconomyHost
	MailDepotHost
	ChannelHost
	GuildHost
	testNPCHost
	Moderation() ModerationStore
}

func setTestPorts(d *Deps, h testHost) {
	d.Monster = h
	d.WorldAdmin = h
	d.EntityLookup = h
	d.Map = h
	d.WorldItems = h
	d.CreatureAppearance = h
	d.Effects = h
	d.Spell = h
	d.Combat = h
	d.Housing = h
	d.PlayerDirectory = h
	d.PlayerEconomy = h
	d.MailDepot = h
	d.Channel = h
	d.Guild = h
	d.NPCControl = h
	d.NPCCommerce = h
	d.NPCPlayerServices = h
	d.CurrentModeration = h.Moderation

	d.Cast, _ = h.(CastHost)
	d.CreatureIcons, _ = h.(CreatureIconsHost)
	d.PlayerParty, _ = h.(PlayerPartyHost)
	d.CastingPlayers, _ = h.(CastingPlayersHost)
	d.PlayerState, _ = h.(PlayerStateHost)
	d.ExperienceStageList, _ = h.(ExperienceStageListHost)
	d.CreaturePath, _ = h.(CreaturePathHost)
	d.PlayerFollow, _ = h.(PlayerFollowHost)
	d.WorldQuery, _ = h.(WorldQueryHost)
	d.TeleportItem, _ = h.(TeleportItemHost)
	d.ItemRelations, _ = h.(ItemRelationsHost)
	d.SearchString, _ = h.(SearchStringHost)
	d.PlayerPartner, _ = h.(PlayerPartnerHost)
	d.WorldTime, _ = h.(WorldTimeHost)
}

func TestLuaOptionalPortsBindIndependently(t *testing.T) {
	cases := []struct {
		binding string
		provide func(*Deps)
	}{
		{"getPlayerCast", func(d *Deps) { d.Cast = &mockCastHost{} }},
		{"getCreaturePartyShield", func(d *Deps) { d.CreatureIcons = &partnerShieldHost{} }},
		{"getPlayerParty", func(d *Deps) { d.PlayerParty = &partyCastHost{} }},
		{"getCastsOnline", func(d *Deps) { d.CastingPlayers = &partyCastHost{} }},
		{"getPlayerModes", func(d *Deps) { d.PlayerState = &playerPathHost{} }},
		{"getExperienceStageList", func(d *Deps) { d.ExperienceStageList = &playerPathHost{} }},
		{"getCreaturePathTo", func(d *Deps) { d.CreaturePath = &playerPathHost{} }},
		{"doPlayerFollowCreature", func(d *Deps) { d.PlayerFollow = &playerPathHost{} }},
		{"getWorldLight", func(d *Deps) { d.WorldQuery = &worldItemHost{} }},
		{"doCreateTeleport", func(d *Deps) { d.TeleportItem = &worldItemHost{} }},
		{"getItemParent", func(d *Deps) { d.ItemRelations = &worldItemHost{} }},
		{"getSearchString", func(d *Deps) { d.SearchString = &worldItemHost{} }},
		{"getWorldTime", func(d *Deps) { d.WorldTime = &partnerShieldHost{} }},
		{"doPlayerSetPartner", func(d *Deps) { d.PlayerPartner = &partnerShieldHost{} }},
	}
	for _, enabled := range cases {
		t.Run(enabled.binding, func(t *testing.T) {
			d, _ := realDeps(t)
			setTestPorts(d, newFakeHost(nil))
			enabled.provide(d)
			NewScriptRuntime(d)
			pending := d.Binder.Pending()
			for _, candidate := range cases {
				if wantPending := candidate.binding != enabled.binding; slices.Contains(pending, candidate.binding) != wantPending {
					t.Errorf("%s pending: want %t", candidate.binding, wantPending)
				}
			}
		})
	}
}

func libFunctions(t testing.TB) [][2]string {
	t.Helper()
	rows := matrixRows(t, "## Lua functions defined in data/lib (datapack)", "| Function | Source | Area | Status |")
	var out [][2]string
	for _, cols := range rows {
		out = append(out, [2]string{strings.TrimSpace(cols[1]), strings.TrimSpace(cols[2])})
	}
	return out
}

func TestLibLoaded(t *testing.T) {
	d, log := realDeps(t)
	in := d.newInterface("Lib Test")
	if !in.InitState() {
		t.Fatal("InitState")
	}
	defer in.Close()
	if log.Len() != 0 {
		t.Fatalf("data/lib load log:\n%s", log.String())
	}
	L := in.State()
	names := libFunctions(t)
	if len(names) != 130 {
		t.Fatalf("MATRIX lists %d library functions, want 130", len(names))
	}
	for _, entry := range names {
		n, origin := entry[0], entry[1]
		var v lua.LValue = L.Get(lua.GlobalsIndex)
		parts := strings.FieldsFunc(n, func(r rune) bool { return r == '.' || r == ':' })
		for _, p := range parts {
			tbl, ok := v.(*lua.LTable)
			if !ok {
				v = lua.LNil
				break
			}
			v = L.GetField(tbl, p)
		}
		fn, ok := v.(*lua.LFunction)
		if !ok {
			t.Errorf("library function %s is undefined (%s)", n, v.Type())
			continue
		}
		file, line, _ := strings.Cut(origin, ":")
		if fn.Proto == nil || filepath.Base(fn.Proto.SourceName) != filepath.Base(file) ||
			strconv.Itoa(fn.Proto.LineDefined) != line {
			t.Errorf("function %s did not come from %s", n, origin)
		}
	}

	path := filepath.Join(d.DataDir, "lib", "000-constant.lua")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original := lua.NewState()
	defer original.Close()
	if err := original.DoFile(path); err != nil {
		t.Fatal(err)
	}
	assign := regexp.MustCompile(`(?m)^([[:alpha:]_][[:alnum:]_]*)[\t ]*=[\t ]*(\S[^\r\n]*)`)
	count := 0
	for _, m := range assign.FindAllStringSubmatch(string(source), -1) {
		if strings.HasPrefix(m[2], "function") {
			continue
		}
		count++
		want, got := original.GetGlobal(m[1]), L.GetGlobal(m[1])
		if want == lua.LNil || !sameLibConstant(got, want) {
			t.Errorf("constant %s differs from the assignment in 000-constant.lua: Go %v, original %v", m[1], got, want)
		}
	}
	if count != 675 {
		t.Fatalf("000-constant.lua: checked %d assignments, want 675", count)
	}
}

func sameLibConstant(got, want lua.LValue) bool {
	if wf, ok := want.(*lua.LFunction); ok {
		gf, ok := got.(*lua.LFunction)
		return ok && gf.Proto != nil && wf.Proto != nil &&
			filepath.Base(gf.Proto.SourceName) == filepath.Base(wf.Proto.SourceName) &&
			gf.Proto.LineDefined == wf.Proto.LineDefined
	}
	wt, ok := want.(*lua.LTable)
	if !ok {
		return got == want
	}
	gt, ok := got.(*lua.LTable)
	if !ok || !sameLibConstant(gt.Metatable, wt.Metatable) {
		return false
	}
	n := 0
	equal := true
	wt.ForEach(func(k, v lua.LValue) {
		n++
		equal = equal && sameLibConstant(gt.RawGet(k), v)
	})
	gt.ForEach(func(_, _ lua.LValue) { n-- })
	return equal && n == 0
}

func TestBinderStats(t *testing.T) {
	d, _ := realDeps(t)
	_ = NewScriptManager(d)
	st := d.Binder.Stats()
	t.Logf("%s; by table {implementations, stubs}: %v", st, st.ByTable)
	if st.Total != 385 || st.Implemented != 47 || st.Stubs != 338 {
		t.Errorf("Binder: %+v", st)
	}
	if got := st.ByTable["bit"]; got != [2]int{12, 0} {
		t.Errorf("bit = %v", got)
	}
	if got := st.ByTable["db"]; got != [2]int{0, 7} {
		t.Errorf("db = %v", got)
	}
	if err := d.Binder.Set("", "naoExiste", nil); err == nil {
		t.Error("Set should reject a name the original does not register")
	}
	if err := d.Binder.Set("db", "query", func(*lua.LState) int { return 0 }); err != nil {
		t.Errorf("Set(db.query) = %v", err)
	}
	if st := d.Binder.Stats(); st.Implemented != 48 {
		t.Errorf("after Set: %+v", st)
	}
}

var update = flag.Bool("update", false, "reescreve luanames_gen.go a partir de reference/3777/src")

var (
	reBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reLineComment  = regexp.MustCompile(`//[^\n]*`)
	reLuaRegister  = regexp.MustCompile(`lua_register\(\s*m_luaState\s*,\s*"(\w+)"`)
	reLuaLRegister = regexp.MustCompile(`luaL_register\(\s*m_luaState\s*,\s*"(\w+)"\s*,\s*LuaInterface::(\w+)\s*\)`)
	reRegEntry     = regexp.MustCompile(`\{\s*"(\w+)"\s*,\s*[\w:]+\s*\}`)
)

func readStripped(t testing.TB, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "reference", "3777", "src", name))
	if err != nil {
		t.Skip("reference/3777/src is missing")
	}
	s := reBlockComment.ReplaceAllString(string(raw), "")
	return reLineComment.ReplaceAllString(s, "")
}

func section(t testing.TB, src, from, to string) string {
	t.Helper()
	i := strings.Index(src, from)
	if i < 0 {
		t.Fatalf("marker %q not found", from)
	}
	src = src[i:]
	if to != "" {
		if j := strings.Index(src, to); j > 0 {
			src = src[:j]
		}
	}
	return src
}

func parseNames(t testing.TB) (globals []string, tables []luaTable, move, npc []string) {
	t.Helper()
	lua := readStripped(t, "luascript.cpp")
	reg := section(t, lua, "void LuaInterface::registerFunctions()", "const luaL_Reg LuaInterface::luaSystemTable[]")
	for _, m := range reLuaRegister.FindAllStringSubmatch(reg, -1) {
		globals = append(globals, m[1])
	}
	for _, m := range reLuaLRegister.FindAllStringSubmatch(reg, -1) {
		arr := section(t, lua, "const luaL_Reg LuaInterface::"+m[2]+"[]", "{NULL, NULL}")
		var names []string
		for _, e := range reRegEntry.FindAllStringSubmatch(arr, -1) {
			names = append(names, e[1])
		}
		tables = append(tables, luaTable{Name: m[1], Names: names})
	}
	for _, m := range reLuaRegister.FindAllStringSubmatch(section(t, readStripped(t, "movement.cpp"), "void MoveEventScript::registerFunctions()", "int32_t MoveEventScript::luaCallFunction"), -1) {
		move = append(move, m[1])
	}
	npcSrc := readStripped(t, "npc.cpp")
	for _, m := range regexp.MustCompile(`lua_register\(\s*m_luaState\s*,\s*"(\w+)"`).FindAllStringSubmatch(section(t, npcSrc, "void NpcScript::registerFunctions()", "}"), -1) {
		npc = append(npc, m[1])
	}
	return
}

func quoteList(names []string) string {
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "\t%q,\n", n)
	}
	return b.String()
}

func generate(t testing.TB) []byte {
	globals, tables, move, npc := parseNames(t)
	var b strings.Builder
	b.WriteString("// SPDX-License-Identifier: GPL-3.0-or-later\n\n")
	b.WriteString("// Code generated by `go test ./internal/script -run TestGeneratedNames -update`; DO NOT EDIT.\n\n")
	b.WriteString("package script\n\n")
	b.WriteString("// luaGlobalNames follows the original LuaInterface::registerFunctions order.\n")
	b.WriteString("var luaGlobalNames = []string{\n" + quoteList(globals) + "}\n\n")
	b.WriteString("// luaTables follows the original luaL_register order.\n")
	b.WriteString("var luaTables = []luaTable{\n")
	for _, tb := range tables {
		fmt.Fprintf(&b, "\t{Name: %q, Names: []string{\n%s\t}},\n", tb.Name, quoteList(tb.Names))
	}
	b.WriteString("}\n\n")
	b.WriteString("// luaMoveEventNames lists bindings added by MoveEventScript::registerFunctions.\n")
	b.WriteString("var luaMoveEventNames = []string{\n" + quoteList(move) + "}\n\n")
	b.WriteString("// luaNpcNames lists bindings added by NpcScript::registerFunctions.\n")
	b.WriteString("var luaNpcNames = []string{\n" + quoteList(npc) + "}\n")
	out, err := format.Source([]byte(b.String()))
	if err != nil {
		t.Fatalf("gofmt: %v", err)
	}
	return out
}

func TestGeneratedNames(t *testing.T) {
	want := generate(t)
	path := "luanames_gen.go"
	if *update {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s is out of date; run go test ./internal/script -run TestGeneratedNames -update", path)
	}
}

func TestNameCountsMatchMatrix(t *testing.T) {
	globals, tables, _, _ := parseNames(t)
	if len(globals) != 352 {
		t.Errorf("globals = %d, MATRIX lists 352", len(globals))
	}
	want := map[string]int{"os": 1, "db": 7, "result": 6, "bit": 12, "std": 7}
	total := len(globals)
	for _, tb := range tables {
		total += len(tb.Names)
		if want[tb.Name] != len(tb.Names) {
			t.Errorf("table %s has %d, MATRIX lists %d", tb.Name, len(tb.Names), want[tb.Name])
		}
	}
	if total != 385 {
		t.Errorf("total = %d, MATRIX lists 385", total)
	}
	seen := map[string]bool{}
	for _, n := range globals {
		if seen[n] {
			t.Logf("global registered twice in the original: %s (the last registration wins)", n)
		}
		seen[n] = true
	}
}

type testWorld struct {
	d     *Deps
	log   *bytes.Buffer
	host  *fakeHost
	sched *fakeScheduler
	db    *fakeDB
	m     *ScriptManager
	hooks *Hooks
	p     *fakeUnit
}

var testPos = position.Position{X: 100, Y: 100, Z: 7}

func newTestWorld(t *testing.T) *testWorld {
	t.Helper()
	d, log := realDeps(t)
	return newTestWorldWithDeps(t, d, log)
}

func newTestWorldWithDeps(t *testing.T, d *Deps, log *bytes.Buffer) *testWorld {
	t.Helper()
	cat := d.Items.(*items.Catalog)
	w := &testWorld{d: d, log: log, host: newFakeHost(cat), sched: newFakeScheduler(), db: &fakeDB{}}
	setTestPorts(d, w.host)
	d.Scheduler, d.DB = w.sched, w.db
	w.p = w.host.add(newFakePlayer(0x10000001, "Tester", testPos))
	w.p.lastLogin = 1700000000
	w.p.sex = 0
	w.tile(testPos, 0)

	w.m = NewScriptManager(d)
	if !w.m.LoadSystem() {
		t.Fatalf("LoadSystem:\n%s", log.String())
	}
	if !w.m.LoadMods() {
		t.Fatalf("LoadMods:\n%s", log.String())
	}
	w.hooks = NewHooks(w.m)
	w.silencePrint()
	log.Reset()
	return w
}

func (w *testWorld) tile(pos position.Position, flags world.TileFlags) {
	if err := w.host.g.LoadTile(pos, uint32(flags), 0, []otbm.ItemData{{ID: 103}}); err != nil {
		panic(err)
	}
}

func (w *testWorld) silencePrint() {
	for _, in := range []interface{ State() *lua.LState }{
		w.m.Weapons.Interface(), w.m.Spells.Interface(), w.m.Actions.Interface(), w.m.TalkActions.Interface(),
		w.m.MoveEvents.Interface(), w.m.CreatureEvents.Interface(), w.m.GlobalEvents.Interface(),
	} {
		L := in.State()
		L.SetGlobal("print", L.NewFunction(func(*lua.LState) int { return 0 }))
	}
}

func (w *testWorld) textsOf(u *fakeUnit) []string {
	var out []string
	for _, t := range u.texts {
		out = append(out, itoaClass(t.class)+" "+t.text)
	}
	return out
}

func itoaClass(c enums.MessageClasses) string { return strconv.Itoa(int(c)) }

func (w *testWorld) loadXML(t *testing.T, xml string, clear func(), parse func(n *tools.XMLNode)) {
	t.Helper()
	doc, err := tools.ParseXML("x.xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	clear()
	for _, n := range doc.Root.Children {
		parse(n)
	}
}

func (w *testWorld) run(t *testing.T, code string) string {
	t.Helper()
	w.log.Reset()
	in := w.m.CreatureEvents.Interface()
	if !in.LoadBuffer(code) {
		t.Fatalf("buffer:\n%s\n%s", code, w.log.String())
	}
	return w.log.String()
}

func (w *testWorld) globalStr(name string) string {
	return w.m.CreatureEvents.Interface().GlobalString(name, "<nil>")
}

func loadNodes(t *testing.T, w *testWorld, xml string, parse func(*tools.XMLNode) bool) {
	t.Helper()
	doc, err := tools.ParseXML("test.xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Root.Children {
		if n.Type == tools.ElementNode && !parse(n) {
			t.Fatalf("fixture did not load: %s", w.log.String())
		}
	}
}

func setGlobalTable(t *testing.T, vm interface{ State() *lua.LState }, name string) *lua.LTable {
	t.Helper()
	L := vm.State()
	tbl := L.NewTable()
	L.SetGlobal(name, tbl)
	return tbl
}

func luaStrings(tbl *lua.LTable) []string {
	var out []string
	for i := 1; i <= tbl.Len(); i++ {
		out = append(out, tbl.RawGetInt(i).String())
	}
	return out
}

func itoa(v int) string { return strconv.Itoa(v) }

var _ = lua.LNil

var addQuotedProbes = []string{
	"", "plain", `a"b`, `a\b`, "a\nb", "a\rb", "a\x00b", "\xE1\xE9", "\x80\xFF", "\t\v\f", "\\\"", "l1\r\nl2", "\"; injected = true --", "x\\\ny", "\x00\x00", "é",
}

type dialog struct {
	itemID uint16
	text   string
}

type unit4b struct {
	health, maxHealth, mana, maxMana, speed int32
	baseMaxHealth, baseMaxMana, soulBonus   int32
	target                                  Creature
	lastPos                                 position.Position
	dir                                     position.Direction
	outfit                                  enums.Outfit
	emblem                                  enums.GuildEmblems

	accountID           uint32
	accountName         string
	premiumDays         int32
	balance             uint64
	ip                  uint32
	ghost               uint16
	magLevel, rawMag    uint32
	skills              map[uint32]uint32
	effectiveSkills     map[uint32]uint32
	money               uint64
	itemCount           map[uint16]uint32
	guildID, rankID     uint32
	guildName, rankName string
	guildNick           string
	guildLevel          enums.GuildLevel
	saveResult          bool
	dialogs             []dialog

	calls []string
}

func (u *fakeUnit) rec(format string, a ...any) { u.calls = append(u.calls, fmt.Sprintf(format, a...)) }

func (u *fakeUnit) Health() int32 { return u.health }

func (u *fakeUnit) MaxHealth() int32 { return u.maxHealth }

func (u *fakeUnit) BaseMaxHealth() int32 { return u.baseMaxHealth }

func (u *fakeUnit) Mana() int32 { return u.mana }

func (u *fakeUnit) MaxMana() int32 { return u.maxMana }

func (u *fakeUnit) BaseMaxMana() int32 { return u.baseMaxMana }

func (u *fakeUnit) Speed() int32 { return u.speed }

func (u *fakeUnit) Target() Creature { return u.target }

func (u *fakeUnit) LastPosition() position.Position { return u.lastPos }

func (u *fakeUnit) Direction() position.Direction { return u.dir }

func (u *fakeUnit) Outfit() enums.Outfit { return u.outfit }

func (u *fakeUnit) Emblem() enums.GuildEmblems { return u.emblem }

func (u *fakeUnit) UnregisterEvent(name string) bool {
	for i, n := range u.events {
		if n == name {
			u.events = append(u.events[:i], u.events[i+1:]...)
			return true
		}
	}
	return false
}

func (u *fakeUnit) AccountID() uint32 { return u.accountID }

func (u *fakeUnit) AccountName() string { return u.accountName }

func (u *fakeUnit) PremiumDays() int32 { return u.premiumDays }

func (u *fakeUnit) Balance() uint64 { return u.balance }

func (u *fakeUnit) IP() uint32 { return u.ip }

func (u *fakeUnit) GhostAccess() uint16 { return u.ghost }

func (u *fakeUnit) MagLevel(ignoreBuffs bool) uint32 {
	if ignoreBuffs {
		return u.rawMag
	}
	return u.magLevel
}

func (u *fakeUnit) SkillLevel(id uint32) (uint32, bool) {
	v, ok := u.skills[id]
	return v, ok
}

func (u *fakeUnit) SkillLevelWithModifiers(id uint32) (uint32, bool) {
	if level, ok := u.effectiveSkills[id]; ok {
		return level, true
	}
	return u.SkillLevel(id)
}

func (u *fakeUnit) Money() uint64 { return u.money }

func (u *fakeUnit) ItemCount(id uint16, subType int32) uint32 {
	u.rec("ItemCount(%d,%d)", id, subType)
	return u.itemCount[id]
}

func (u *fakeUnit) SendFYIBox(text string) { u.rec("SendFYIBox(%q)", text) }

func (u *fakeUnit) ShowTextDialog(itemID uint16, text string) {
	u.rec("ShowTextDialog(%d,%q)", itemID, text)
	u.dialogs = append(u.dialogs, dialog{itemID, text})
}

func (u *fakeUnit) SetSex(sex uint16) { u.rec("SetSex(%d)", sex); u.sex = sex }

func (u *fakeUnit) SetGroup(id uint32) { u.rec("SetGroup(%d)", id); u.groupID = id }

func (u *fakeUnit) Save(shallow bool) bool {
	u.rec("Save(%v)", shallow)
	return u.saveResult
}

func (u *fakeUnit) SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16) {
	u.rec("SendChannelMessage(%q,%q,%d,%d)", author, text, t, ch)
}

func (u *fakeUnit) SendToChannel(from Creature, t enums.SpeakClasses, text string, ch uint16, time uint32) {
	u.rec("SendToChannel(%d,%d,%q,%d,%d)", from.ID(), t, text, ch, time)
}

func (u *fakeUnit) GuildID() uint32 { return u.guildID }

func (u *fakeUnit) GuildName() string { return u.guildName }

func (u *fakeUnit) RankID() uint32 { return u.rankID }

func (u *fakeUnit) RankName() string { return u.rankName }

func (u *fakeUnit) GuildNick() string { return u.guildNick }

func (u *fakeUnit) GuildLevel() enums.GuildLevel { return u.guildLevel }

type host4b struct {
	calls []string

	byName        map[string]Creature
	wildcard      func(name string) (Player, enums.ReturnValue)
	guidByName    map[string]uint32
	nameByGUID    map[uint32]string
	ipByName      map[string]uint32
	accByName     map[string]uint32
	accByAccount  map[string]uint32
	removeMoneyOK bool
	groups        map[uint32]*datapack.Group
	vocations     map[uint32]*datapack.Vocation
	promoted      map[uint32]int32
	monsters      map[string]*datapack.MonsterType
	itemIDs       map[string]uint16
	waypoints     []world.Waypoint
	stage         float64
	spectators    []Creature
	cleanTileOK   bool
	tileAdd       enums.ReturnValue
	cleanedMap    uint32
	gameState     world.GameState
	worldType     uint8
	upTime        uint32
	talkFn        func(name string, c Creature, words, param string) bool
	store         ModerationStore
	channelUsers  map[uint16][]Player
	houseOfGUID   map[uint32]uint32
	houses        []HouseRef
	towns         []TownRef
	setOwner      func(houseID, owner uint32, clean bool) (ok, found bool)
	housesKnown   map[uint32]bool
	auctions      bool
	guildIDs      map[string]uint32
	motds         map[uint32]string
	guildAdd      uint32
	emblemFor     enums.GuildEmblems
	illusion      enums.ReturnValue
	summon        enums.ReturnValue
	closestFree   position.Position
	closestOK     bool
}

func (h *fakeHost) rec(format string, a ...any) { h.calls = append(h.calls, fmt.Sprintf(format, a...)) }

func (h *fakeHost) CreatureByName(name string) Creature { return h.byName[name] }

func (h *fakeHost) PlayerByNameWildcard(name string) (Player, enums.ReturnValue) {
	if h.wildcard == nil {
		return nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
	}
	return h.wildcard(name)
}

func (h *fakeHost) PlayerGUIDByName(name string, multiworld bool) (uint32, bool) {
	h.rec("PlayerGUIDByName(%q,%v)", name, multiworld)
	g, ok := h.guidByName[name]
	return g, ok
}

func (h *fakeHost) PlayerNameByGUID(guid uint32, multiworld bool) (string, bool) {
	h.rec("PlayerNameByGUID(%d,%v)", guid, multiworld)
	n, ok := h.nameByGUID[guid]
	return n, ok
}

func (h *fakeHost) IPByName(name string) uint32 { return h.ipByName[name] }

func (h *fakeHost) AccountIDByName(name string) uint32 { return h.accByName[name] }

func (h *fakeHost) AccountIDByAccount(a string) uint32 { return h.accByAccount[a] }

func (h *fakeHost) AddPremiumDays(p Player, days int32) { h.rec("AddPremiumDays(%d,%d)", p.ID(), days) }

func (h *fakeHost) AddMoney(p Player, money int64) { h.rec("AddMoney(%d,%d)", p.ID(), money) }

func (h *fakeHost) RemoveMoney(p Player, money int64) bool {
	h.rec("RemoveMoney(%d,%d)", p.ID(), money)
	return h.removeMoneyOK
}

func (h *fakeHost) ClosestFreeTile(c Creature, pos position.Position, extended, ignoreHouse bool) (position.Position, bool) {
	h.rec("ClosestFreeTile(%d,%v,%v,%v)", c.ID(), pos, extended, ignoreHouse)
	return h.closestFree, h.closestOK
}

func (h *fakeHost) ChangeOutfit(c Creature, o enums.Outfit) { h.rec("ChangeOutfit(%d,%+v)", c.ID(), o) }

func (h *fakeHost) IllusionItem(c Creature, id uint16, time int32) enums.ReturnValue {
	h.rec("IllusionItem(%d,%d,%d)", c.ID(), id, time)
	return h.illusion
}

func (h *fakeHost) IllusionMonster(c Creature, name string, time int32) enums.ReturnValue {
	h.rec("IllusionMonster(%d,%q,%d)", c.ID(), name, time)
	return h.illusion
}

func (h *fakeHost) PlaceSummon(c Creature, name string) enums.ReturnValue {
	h.rec("PlaceSummon(%d,%q)", c.ID(), name)
	return h.summon
}

func (h *fakeHost) Group(id uint32) *datapack.Group { return h.groups[id] }

func (h *fakeHost) Vocation(id uint32) *datapack.Vocation { return h.vocations[id] }

func (h *fakeHost) PromotedVocation(id uint32) int32 { return h.promoted[id] }

func (h *fakeHost) MonsterType(name string) (*datapack.MonsterType, bool) {
	m, ok := h.monsters[name]
	return m, ok
}

func (h *fakeHost) ItemIDByName(name string) (uint16, bool) { id, ok := h.itemIDs[name]; return id, ok }

func (h *fakeHost) Waypoint(name string) (position.Position, bool) {
	for _, w := range h.waypoints {
		if w.Name == name {
			return w.Pos, true
		}
	}
	return position.Position{}, false
}

func (h *fakeHost) Waypoints() []world.Waypoint { return h.waypoints }

func (h *fakeHost) AddWaypoint(name string, pos position.Position) {
	h.rec("AddWaypoint(%q,%v)", name, pos)
	h.waypoints = append(h.waypoints, world.Waypoint{Name: name, Pos: pos})
}

func (h *fakeHost) ExperienceStage(level uint32, divider float64) float64 {
	h.rec("ExperienceStage(%d,%v)", level, divider)
	return h.stage
}

func (h *fakeHost) AddCreatureSquare(target Creature, color uint8, to Creature) {
	h.rec("AddCreatureSquare(%s,%d,%s)", toName(target), color, toName(to))
}

func (h *fakeHost) AnimatedText(pos position.Position, text string, color uint8, to Creature) {
	h.rec("AnimatedText(%v,%q,%d,%s)", pos, text, color, toName(to))
}

func (h *fakeHost) DistanceShoot(from, to position.Position, effect uint8, c Creature) {
	h.rec("DistanceShoot(%v,%v,%d,%s)", from, to, effect, toName(c))
}

func toName(c Creature) string {
	if c == nil {
		return "all"
	}
	return fmt.Sprint(c.ID())
}

func (h *fakeHost) Spectators(pos position.Position, rx, ry int32, multifloor bool) []Creature {
	h.rec("Spectators(%v,%d,%d,%v)", pos, rx, ry, multifloor)
	return h.spectators
}

func (h *fakeHost) CleanTile(pos position.Position, force bool) bool {
	h.rec("CleanTile(%v,%v)", pos, force)
	return h.cleanTileOK
}

func (h *fakeHost) TileAddItem(pos position.Position, it *world.Item) (enums.ReturnValue, bool) {
	h.rec("TileAddItem(%v)", pos)
	return h.tileAdd, true
}

func (h *fakeHost) SaveServer(shallow bool) { h.rec("SaveServer(%v)", shallow) }

func (h *fakeHost) CleanMap() uint32 { return h.cleanedMap }

func (h *fakeHost) GameState() world.GameState { return h.gameState }

func (h *fakeHost) SetGameState(s world.GameState) { h.rec("SetGameState(%d)", s) }

func (h *fakeHost) ReloadInfo(k world.ReloadKind, pid uint32) { h.rec("ReloadInfo(%d,%d)", k, pid) }

func (h *fakeHost) WorldUpTime() uint32 { return h.upTime }

func (h *fakeHost) WorldType() uint8 { return h.worldType }

func (h *fakeHost) SetWorldType(t uint8) { h.rec("SetWorldType(%d)", t); h.worldType = t }

func (h *fakeHost) TalkFunction(name string, c Creature, words, param string) bool {
	h.rec("TalkFunction(%q,%d,%q,%q)", name, c.ID(), words, param)
	return h.talkFn != nil && h.talkFn(name, c, words, param)
}

func (h *fakeHost) Moderation() ModerationStore { return h.store }

func (h *fakeHost) ChannelUsers(ch uint16) ([]Player, bool) {
	u, ok := h.channelUsers[ch]
	return u, ok
}

func (h *fakeHost) HouseByPlayerGUID(guid uint32) (uint32, bool) {
	id, ok := h.houseOfGUID[guid]
	return id, ok
}

func (h *fakeHost) Houses() []HouseRef { return h.houses }

func (h *fakeHost) Towns() []TownRef { return h.towns }

func (h *fakeHost) SetHouseOwner(houseID, owner uint32, clean bool) (bool, bool) {
	h.rec("SetHouseOwner(%d,%d,%v)", houseID, owner, clean)
	if h.setOwner == nil {
		return false, false
	}
	return h.setOwner(houseID, owner, clean)
}

func (h *fakeHost) SetHouseAccessList(houseID, listID uint32, text string) bool {
	h.rec("SetHouseAccessList(%d,%d,%q)", houseID, listID, text)
	return true
}

func (h *fakeHost) CleanHouse(houseID uint32) bool {
	h.rec("CleanHouse(%d)", houseID)
	return h.housesKnown[houseID]
}

func (h *fakeHost) UpdateHouseAuctions() bool { return h.auctions }

func (h *fakeHost) SetPlayerGuildID(p Player, id uint32) bool {
	h.rec("SetPlayerGuildID(%d,%d)", p.ID(), id)
	return id != 0
}

func (h *fakeHost) SetPlayerGuildLevel(p Player, level enums.GuildLevel, rank uint32) bool {
	h.rec("SetPlayerGuildLevel(%d,%d,%d)", p.ID(), level, rank)
	return true
}

func (h *fakeHost) SetPlayerGuildNick(p Player, nick string) {
	h.rec("SetPlayerGuildNick(%d,%q)", p.ID(), nick)
}

func (h *fakeHost) GuildIDByName(name string) (uint32, bool) {
	id, ok := h.guildIDs[name]
	return id, ok
}

func (h *fakeHost) GuildMotd(id uint32) (string, bool) { m, ok := h.motds[id]; return m, ok }

func (h *fakeHost) GuildAddEnemy(guild, enemy uint32, war enums.War) uint32 {
	h.rec("GuildAddEnemy(%d,%d,%d,%d)", guild, enemy, war.War, war.Type)
	return h.guildAdd
}

func (h *fakeHost) GuildRemoveEnemy(guild, enemy uint32) uint32 {
	h.rec("GuildRemoveEnemy(%d,%d)", guild, enemy)
	return h.guildAdd
}

func (h *fakeHost) GuildEmblemFor(c, target Creature) enums.GuildEmblems {
	h.rec("GuildEmblemFor(%d,%d)", c.ID(), target.ID())
	return h.emblemFor
}

func (h *fakeHost) SetGuildEmblem(c Creature, e enums.GuildEmblems) {
	h.rec("SetGuildEmblem(%d,%d)", c.ID(), e)
}

var _ ModerationStore = (*fakeStore)(nil)

const referenceRoot = "../../reference/3777/"
