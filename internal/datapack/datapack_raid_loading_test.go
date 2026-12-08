// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"github.com/bitebait/otz/internal/position"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const raidRefData = "../../reference/3777/data/raids"

func raidTree(t *testing.T, files map[string]string) (xmlPath, prefix string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "raids")
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "raids.xml"), dir + string(filepath.Separator)
}

func raidCheckWarnings(t *testing.T, got []Warning, want ...string) {
	t.Helper()
	g := make([]string, len(got))
	for i, w := range got {
		g[i] = w.Msg
	}
	if len(g) != len(want) {
		t.Fatalf("warnings (%d):\n%s\nwant (%d):\n%s", len(g), strings.Join(g, "\n"), len(want), strings.Join(want, "\n"))
	}
	for i := range g {
		if want[i] != "*" && g[i] != want[i] {
			t.Errorf("warning %d:\n got %q\nwant %q", i, g[i], want[i])
		}
	}
}

func raidXMLCount(t *testing.T, path string) (root string, byName map[string]int) {
	t.Helper()
	e := readEls(t, path)
	byName = map[string]int{}
	for _, child := range e.Kids {
		byName[child.Name]++
	}
	return e.Name, byName
}

func raidKinds(evs []RaidEvent) map[string]int {
	m := map[string]int{}
	for _, e := range evs {
		m[string(e.Kind())]++
	}
	return m
}

func TestRaidRealRaidsXML(t *testing.T) {
	needRef(t)
	path := filepath.Join(raidRefData, "raids.xml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	noComments := regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(string(data), "")
	if n := len(regexp.MustCompile(`<raid[\s/>]`).FindAllString(noComments, -1)); n != 0 {
		t.Fatalf("regex: %d raids outside comments, want 0", n)
	}
	if root, by := raidXMLCount(t, path); root != "raids" || by["raid"] != 0 {
		t.Fatalf("encoding/xml: root %q, raid=%d", root, by["raid"])
	}

	rs, w, err := LoadRaids(path)
	if err != nil {
		t.Fatal(err)
	}
	if rs.Len() != 0 || len(rs.All()) != 0 || len(w) != 0 {
		t.Errorf("Len=%d warnings=%v", rs.Len(), w)
	}
}

func TestRaidRealExamples(t *testing.T) {
	needRef(t)
	data, err := os.ReadFile(filepath.Join(raidRefData, "raids.xml"))
	if err != nil {
		t.Fatal(err)
	}
	lines := regexp.MustCompile(`<raid [^>]*/>`).FindAllString(string(data), -1)
	if len(lines) != 2 {
		t.Fatalf("regex found %d example raids", len(lines))
	}
	ex, err := os.ReadFile(filepath.Join(raidRefData, "example.xml"))
	if err != nil {
		t.Fatal(err)
	}
	xmlPath, prefix := raidTree(t, map[string]string{
		"raids.xml":   "<raids>\n" + strings.Join(lines, "\n") + "\n</raids>",
		"example.xml": string(ex),
	})
	root, byName := raidXMLCount(t, prefix+"example.xml")
	if root != "raid" || byName["singlespawn"] != 4 || byName["effect"] != 1 || byName["itemspawn"] != 1 || len(byName) != 3 {
		t.Fatalf("encoding/xml: %q %v", root, byName)
	}

	rs, w, err := LoadRaids(xmlPath)
	if err != nil {
		t.Fatal(err)
	}
	raidCheckWarnings(t, w)
	if rs.Len() != 2 {
		t.Fatalf("Len = %d", rs.Len())
	}
	want := []struct {
		name string
		ref  RaidRefType
	}{{"Example", RaidRefSingle}, {"Example2", RaidRefBlock}}
	for i, wnt := range want {
		r := rs.At(i)
		if r.Name() != wnt.name || r.RefType() != wnt.ref || !r.UsesRef() || r.Ref() || !r.Enabled() ||
			r.Interval() != 120 || r.Margin() != 0 || r.File() != prefix+"example.xml" {
			t.Errorf("raid %d = %+v", i, r)
		}
		evs := r.Events()
		if len(evs) != 6 {
			t.Fatalf("%s: %d events", r.Name(), len(evs))
		}
		if k := raidKinds(evs); k["singlespawn"] != 4 || k["effect"] != 1 || k["itemspawn"] != 1 {
			t.Errorf("%s: types %v", r.Name(), k)
		}
		pos := position.Position{X: 95, Y: 117, Z: 7}
		exp := []RaidEvent{
			RaidSingleSpawnEvent{RaidEventBase{10100, false}, "Rat", pos},
			RaidSingleSpawnEvent{RaidEventBase{10200, false}, "Rat", pos},
			RaidSingleSpawnEvent{RaidEventBase{10300, false}, "Rat", pos},
			RaidSingleSpawnEvent{RaidEventBase{20100, true}, "Cave Rat", pos},
			RaidEffectEvent{RaidEventBase{24000, false}, 0x28, pos},
			RaidItemSpawnEvent{RaidEventBase{25000, false}, 2464, "", true, -1, 100000, pos},
		}
		if !reflect.DeepEqual(evs, exp) {
			t.Errorf("%s: events\n got %#v\nwant %#v", r.Name(), evs, exp)
		}
	}
	if rs.ByName("EXAMPLE2") != rs.At(1) || rs.ByName("none") != nil {
		t.Error("ByName")
	}
}

func TestRaidsXMLFatalAndMalformed(t *testing.T) {

	p, _ := raidTree(t, nil)
	rs, w, err := LoadRaids(p)
	if err == nil || rs != nil {
		t.Fatalf("expected an error: %v %v", rs, err)
	}
	raidCheckWarnings(t, w, "[Warning - Raids::loadFromXml] Could not load raids file.", "*")

	p, _ = raidTree(t, map[string]string{"raids.xml": "<raids><raid></raids>"})
	rs, w, err = LoadRaids(p)
	if err == nil || rs != nil {
		t.Fatalf("expected an error: %v %v", rs, err)
	}
	raidCheckWarnings(t, w, "[Warning - Raids::loadFromXml] Could not load raids file.", "*")

	p, _ = raidTree(t, map[string]string{"raids.xml": "<raid/>"})
	rs, w, err = LoadRaids(p)
	if err == nil || rs != nil {
		t.Fatalf("expected an error: %v %v", rs, err)
	}
	raidCheckWarnings(t, w, "[Error - Raids::loadFromXml] Malformed raids file.")
}

const raidOneEvent = `<raid><announce message="x" type="blue"/></raid>`

func TestRaidParseRaidNodeMessages(t *testing.T) {
	big := 100000000
	p, prefix := raidTree(t, map[string]string{
		"raids.xml": `<raids>
	<!-- comments and text are ignored without a warning -->
	<other name="x"/>
	<raid interval2="1"/>
	<raid name="NoInterval"/>
	<raid name="Zero" interval2="0" file="a.xml"/>
	<raid name="Neg" interval2="-3" file="a.xml"/>
	<raid name="Text" interval2="abc" file="a.xml"/>
	<raid name="Def" interval2="5"/>
	<raid name="Missing" interval2="1" file="nope.xml" margin="2"/>
	<raid name="Bad" interval2="1" file="bad.xml" margin="2"/>
	<raid name="Weird" interval2="1" file="a.xml" margin="2" reftype="odd"/>
	<raid name="Upper" interval2="1" file="a.xml" margin="2" reftype="BLOCK" ref="Yes" enabled="no"/>
	<raid name="Alt" interval2="1" file="a.xml" margin="2" refType="Single" ref="1" enabled="0"/>
	<raid name="Both" interval2="1" file="a.xml" margin="2" reftype="single" refType="block" ref="false" enabled="true"/>
	<raid name="None" interval2="1" file="a.xml" margin="2" reftype="None" ref="true" enabled="2"/>
	<raid name="Wrap" interval2="` + fmt.Sprint(big) + `" file="a.xml" margin="-1"/>
	<raid name="Wrap2" interval2="1" file="a.xml" margin="100000"/>
	<raid name="Nação" interval2="1" file="a.xml" margin="0"/>
	<raid name="example" interval2="9" file="a.xml" margin="0"/>
	<raid name="Example" interval2="1" file="a.xml" margin="0"/>
</raids>`,
		"a.xml":   raidOneEvent,
		"Def.xml": raidOneEvent,
		"bad.xml": `<raids/>`,
	})
	rs, w, err := LoadRaids(p)
	if err != nil {
		t.Fatal(err)
	}
	raidCheckWarnings(t, w,
		"[Error - Raids::parseRaidNode] name tag missing for raid.",
		"[Error - Raids::parseRaidNode] interval2 tag missing or divided by 0 for raid NoInterval",
		"[Error - Raids::parseRaidNode] interval2 tag missing or divided by 0 for raid Zero",
		"[Error - Raids::parseRaidNode] interval2 tag missing or divided by 0 for raid Neg",
		"[Error - Raids::parseRaidNode] interval2 tag missing or divided by 0 for raid Text",
		"[Warning - Raids::parseRaidNode] file tag missing for raid Def, using default: Def.xml",
		"[Warning - Raids::parseRaidNode] margin tag missing for raid Def, using default: 0",
		"[Error - Raid::loadFromXml] Could not load raid file ("+prefix+"nope.xml).",
		"*",
		"[Fatal - Raids::parseRaidNode] failed to load raid Missing",
		"[Error - Raid::loadFromXml] Malformed raid file ("+prefix+"bad.xml).",
		"[Fatal - Raids::parseRaidNode] failed to load raid Bad",
		`[Warning - Raids::parseRaidNode] Unknown reftype "odd" for raid Weird`,
	)

	type exp struct {
		name     string
		interval uint32
		margin   uint64
		ref      RaidRefType
		r, en    bool
		file     string
	}
	wrapInterval := uint32((int64(big) * 60) & 0xFFFFFFFF)
	wrapMargin := uint64(int64(int32((int64(100000) * 60 * 1000) & 0xFFFFFFFF)))
	want := []exp{
		{"Def", 300, 0, RaidRefNone, false, true, prefix + "Def.xml"},
		{"Weird", 60, 120000, RaidRefNone, false, true, prefix + "a.xml"},
		{"Upper", 60, 120000, RaidRefBlock, true, false, prefix + "a.xml"},
		{"Alt", 60, 120000, RaidRefSingle, true, false, prefix + "a.xml"},
		{"Both", 60, 120000, RaidRefSingle, false, true, prefix + "a.xml"},
		{"None", 60, 120000, RaidRefNone, true, true, prefix + "a.xml"},
		{"Wrap", wrapInterval, ^uint64(0) - 59999, RaidRefNone, false, true, prefix + "a.xml"},
		{"Wrap2", 60, wrapMargin, RaidRefNone, false, true, prefix + "a.xml"},
		{"Na\xe7\xe3o", 60, 0, RaidRefNone, false, true, prefix + "a.xml"},
		{"example", 540, 0, RaidRefNone, false, true, prefix + "a.xml"},
		{"Example", 60, 0, RaidRefNone, false, true, prefix + "a.xml"},
	}
	if rs.Len() != len(want) {
		t.Fatalf("Len = %d, want %d", rs.Len(), len(want))
	}
	for i, e := range want {
		r := rs.At(i)
		got := exp{r.Name(), r.Interval(), r.Margin(), r.RefType(), r.Ref(), r.Enabled(), r.File()}
		if got != e {
			t.Errorf("raid %d:\n got %+v\nwant %+v", i, got, e)
		}
		if r.UsesRef() != (e.ref != RaidRefNone) {
			t.Errorf("%s: UsesRef", r.Name())
		}
	}
	if rs.ByName("EXAMPLE") != rs.At(9) {
		t.Error("ByName should return the first match")
	}
	if rs.ByName("nação") != nil || rs.ByName("NA\xe7\xe3O") != rs.At(8) {
		t.Error("ByName: case-insensitive comparison applies only to ASCII")
	}
}

func TestRaidBaseRefAndDelay(t *testing.T) {
	p, _ := raidTree(t, map[string]string{
		"raids.xml": `<raids><raid name="R" interval2="1" file="r.xml" margin="0" ref="yes"/><raid name="Q" interval2="1" file="q.xml" margin="0"/></raids>`,
		"r.xml": `<raid>
	<singlespawn name="A" x="1" y="1" z="1" delay="5000"/>
	<singlespawn name="B" x="1" y="1" z="1" ref="no" delay="50"/>
	<singlespawn name="C" x="1" y="1" z="1" ref="0" delay="-7"/>
	<singlespawn name="D" x="1" y="1" z="1" delay="100"/>
	<singlespawn name="E" x="1" y="1" z="1" delay="x"/>
</raid>`,
		"q.xml": `<raid><singlespawn name="A" x="1" y="1" z="1" ref="TRUE"/><singlespawn name="B" x="1" y="1" z="1" ref="nope"/></raid>`,
	})
	rs, w, err := LoadRaids(p)
	if err != nil {
		t.Fatal(err)
	}
	raidCheckWarnings(t, w)
	type rd struct {
		name  string
		delay uint32
		ref   bool
	}
	var got []rd
	for _, r := range rs.All() {
		for _, e := range r.Events() {
			got = append(got, rd{r.Name() + e.(RaidSingleSpawnEvent).MonsterName, e.Base().Delay, e.Base().Ref})
		}
	}
	want := []rd{

		{"RB", 100, false}, {"RC", 100, false}, {"RD", 100, true}, {"RE", 100, true}, {"RA", 5000, true},
		{"QA", 100, true}, {"QB", 100, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestRaidFileIgnoresUnknown(t *testing.T) {
	p, _ := raidTree(t, map[string]string{
		"raids.xml": `<raids><raid name="R" interval2="1" file="r.xml" margin="0"/></raids>`,
		"r.xml":     `<raid><!-- c --><foo/><ANNOUNCE message="x"/>text<monster name="x"/></raid>`,
	})
	rs, w, err := LoadRaids(p)
	if err != nil {
		t.Fatal(err)
	}
	raidCheckWarnings(t, w)
	if rs.Len() != 1 || len(rs.At(0).Events()) != 0 {
		t.Errorf("Len=%d events=%v", rs.Len(), rs.At(0).Events())
	}
}

func TestRaidEventOrderStdSort(t *testing.T) {
	g := raidSortGolden[0]
	if g.n != 17 || g.heap {
		t.Fatal("unexpected golden output")
	}
	st := g.seed
	var sb strings.Builder
	sb.WriteString("<raid>")
	for i := 0; i < g.n; i++ {
		st = (st*1103515245 + 12345) & 0x7fffffff
		fmt.Fprintf(&sb, `<announce message="e%d" type="blue" delay="%d"/>`, i, 100+(st>>16)%uint32(g.m))
	}
	sb.WriteString("</raid>")
	p, _ := raidTree(t, map[string]string{
		"raids.xml": `<raids><raid name="R" interval2="1" file="r.xml" margin="0"/></raids>`,
		"r.xml":     sb.String(),
	})
	rs, w, err := LoadRaids(p)
	if err != nil {
		t.Fatal(err)
	}
	raidCheckWarnings(t, w)
	var got []string
	for _, e := range rs.At(0).Events() {
		got = append(got, e.(RaidAnnounceEvent).Message)
	}
	var want []string
	for _, id := range g.want {
		want = append(want, fmt.Sprintf("e%d", id))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestModRaidsPathsScriptOrderAndExactReplacement(t *testing.T) {
	index, dataIndexDir := raidTree(t, map[string]string{
		"raids.xml": `<raids><raid name="Echo" interval2="1" file="base.xml" margin="0"/></raids>`,
		"base.xml":  raidOneEvent,
	})
	_, modsRaidDir := raidTree(t, map[string]string{"mod.xml": `<raid>
		<script delay="900" file="ok.lua">ignored</script>
		<script delay="800" file=""/>
		<script delay="50"><![CDATA[_result = false]]></script>
		<announce delay="200" message="x" type="blue"/>
	</raid>`})
	modsRoot, dataRoot := filepath.Dir(filepath.Clean(modsRaidDir)), filepath.Dir(filepath.Clean(dataIndexDir))
	dataDir := dataRoot + "/raids/"
	var seen []RaidScriptSource
	opt := RaidOptions{ConfigureScript: func(source RaidScriptSource) (bool, []Warning) {
		seen = append(seen, source)
		if source.HasFile && source.File == "" {
			return false, []Warning{{Msg: "VM error"}}
		}
		return true, nil
	}}
	parse := func(name, file string) (*Raid, []Warning) {
		t.Helper()
		node := parseFixtureXML(t, "mod.xml", `<raid name="`+name+`" interval2="2" file="`+file+`" margin="3"/>`)
		return ParseRaidNode(node, modsRoot, dataRoot, opt)
	}
	raid, warnings := parse("Echo", "mod.xml")
	xmlFile := modsRoot + "/raids/mod.xml"
	loadError := "[Error - Raid::loadFromXml] Could not configure raid in file: " + xmlFile + ", eventNode: script"
	raidCheckWarnings(t, warnings,
		"VM error", "[Error - ScriptEvent::configureRaidEvent] Cannot load raid script file ().", loadError)
	if len(seen) != 3 {
		t.Fatalf("VM received %d nodes", len(seen))
	}
	if seen[0].File != "ok.lua" || !seen[0].HasFile || seen[0].Buffer != "" || !seen[1].HasFile || seen[1].File != "" || seen[2].HasFile || seen[2].Buffer != "_result = false" {
		t.Fatalf("source order and precedence: %+v", seen)
	}
	for _, source := range seen {
		if source.XMLFile != xmlFile || source.NodeName != "script" || source.LibDir != dataDir+"lib/" || source.ScriptsDir != dataDir+"scripts/" {
			t.Fatalf("load paths: %+v", source)
		}
	}
	if raid.File() != xmlFile || raid.Interval() != 120 || raid.Margin() != 180000 {
		t.Fatalf("file or units: %+v", raid)
	}
	if ev := raid.Events(); len(ev) != 3 || ev[0].Kind() != RaidEventScript || ev[0].Base().Delay != 100 ||
		ev[1].Kind() != RaidEventAnnounce || ev[2] != (RaidScriptEvent{RaidEventBase: RaidEventBase{Delay: 900}, File: dataDir + "scripts/ok.lua"}) {
		t.Fatalf("accepted events: %+v", ev)
	}
	other, _ := parse("echo", "mod.xml")
	prior, _ := (*Raids)(nil).WithRaid(raid, false)
	prior, _ = prior.WithRaid(other, false)
	all, warnings, err := LoadRaidsWith(index, RaidOptions{Prior: prior})
	if err != nil || len(warnings) != 0 || all.Len() != 3 || all.ByName("ECHO") != raid || all.At(1) != other || prior.Len() != 2 {
		t.Fatalf("raid order: %v %v %v", all, warnings, err)
	}
	missing, warnings := parse("Echo", "missing.xml")
	if out, removed := all.WithRaid(missing, true); missing != nil || len(warnings) != 3 || out != all || len(removed) != 0 {
		t.Fatalf("failed reload should preserve the registry: %v %v %v", missing, warnings, removed)
	}
	replacement, _ := parse("Echo", "mod.xml")
	updated, removed := all.WithRaid(replacement, true)
	if !slices.Equal(updated.All(), []*Raid{other, replacement}) || !slices.Equal(removed, []*Raid{raid, all.At(2)}) || updated.ByName("ECHO") != other {
		t.Fatalf("case-sensitive replacement: %v, removed=%v", updated.All(), removed)
	}
}
