// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

const (
	refRoot = "../../reference/3777"
	refData = refRoot + "/data"
)

func needRef(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(refRoot); os.IsNotExist(err) {
		t.Skip("reference/3777 is required for the original datapack")
	} else if err != nil {
		t.Fatal(err)
	}
}

type referenceElement struct {
	Name string
	Attr map[string]string
	Kids []*referenceElement
}

// readReferenceXML decodes fixture expectations independently of the production loader.
func readReferenceXML(path string) (*referenceElement, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := xml.NewDecoder(f)
	var stack []*referenceElement
	var root *referenceElement
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			n := &referenceElement{Name: e.Name.Local, Attr: map[string]string{}}
			for _, a := range e.Attr {
				n.Attr[a.Name.Local] = a.Value
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.Kids = append(p.Kids, n)
			} else {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	return root, nil
}

func readEls(t *testing.T, path string) *referenceElement {
	t.Helper()
	root, err := readReferenceXML(path)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func (n *referenceElement) kids(name string) []*referenceElement {
	var out []*referenceElement
	for _, k := range n.Kids {
		if k.Name == name {
			out = append(out, k)
		}
	}
	return out
}

func num(t *testing.T, s string) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("number %q: %v", s, err)
	}
	return f
}

func TestStages(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "stages.xml")
	s, w, err := LoadStages(path, true, 0)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	cases := map[int32]float32{0: 0, 1: 7, 8: 7, 9: 6, 20: 6, 21: 5, 50: 5, 51: 4, 100: 4, 101: 5, 5000: 0}
	for level, want := range cases {
		if got := s.Multiplier(level); got != want {
			t.Errorf("Multiplier(%d) = %v, want %v", level, got, want)
		}
	}
	if s.LastStageLevel() != 101 || s.ExperienceStage(900, 2) != 10 || s.ExperienceStage(30, 1) != 5 || s.ExperienceStage(8, 0.5) != 3.5 {
		t.Errorf("ExperienceStage: last=%d %v %v %v", s.LastStageLevel(), s.ExperienceStage(900, 2), s.ExperienceStage(30, 1), s.ExperienceStage(8, 0.5))
	}
	if s2, _, _ := LoadStages(path, true, 3); len(s2.Ranges()) != 0 {
		t.Error("Stages for a different world ID should be ignored")
	}
	if s3, w, err := LoadStages("/nao/existe.xml", false, 0); err != nil || w != nil || len(s3.Ranges()) != 0 {
		t.Error("Disabling stages should skip opening the file")
	}
	if _, w, err := LoadStages("/nao/existe.xml", true, 0); err == nil || w[0].Msg != "[Warning - Game::loadExperienceStages] Cannot load stages file." {
		t.Errorf("missing file: %v %v", err, w)
	}
}

func TestChannels(t *testing.T) {
	needRef(t)
	voc, _, err := LoadVocations(filepath.Join(refData, "XML", "vocations.xml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(refData, "XML", "channels.xml")
	c, w, err := LoadChannels(path, voc)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	root := readEls(t, path)
	want := root.kids("channel")
	if len(want) != 10 || c.Len() != 8 || c.PartyName != "Party" || c.Private == nil || c.Private.Name != "Private Chat Channel" {
		t.Errorf("channels: %d in file, %d normal, party=%q private=%v", len(want), c.Len(), c.PartyName, c.Private)
	}
	trade, _ := c.Get(6)
	if trade.Name != "Trade" || trade.Level != 8 || trade.MutedTicks != 120000 || trade.ConditionID != 2 || trade.ConditionMessage != "You may only place one offer in two minutes." {
		t.Errorf("Trade = %+v", trade)
	}
	for id := int32(1); id <= 8; id++ {
		if !trade.CheckVocation(uint32(id)) {
			t.Errorf("Trade should accept vocation %d", id)
		}
	}
	if trade.CheckVocation(0) || trade.CheckVocation(9) {
		t.Error("Trade accepted a vocation outside the filter")
	}
	rook, _ := c.Get(7)
	if rook.ConditionID != 3 || !rook.CheckVocation(0) || rook.CheckVocation(1) {
		t.Errorf("Trade-Rookgaard = %+v", rook)
	}
	staff, _ := c.Get(2)
	if staff.Access != 3 || staff.Level != 1 || staff.ConditionID != -1 || staff.ConditionMessage != "You are muted." || !staff.CheckVocation(5) || staff.Flags != ChannelFlagEnabled|ChannelFlagActive {
		t.Errorf("Staff = %+v", staff)
	}
	rvr, _ := c.Get(3)
	if !rvr.HasFlag(ChannelFlagLogged) {
		t.Error("Rule Violations should have logging enabled")
	}
	if all := c.All(); len(all) != 8 || all[0].ID != 2 || all[7].ID != 9 {
		t.Errorf("order: %v", all)
	}
}

func TestChannelParsingDetails(t *testing.T) {
	voc := &Vocations{byID: map[uint32]*Vocation{}, def: newVocation(0)}
	p := filepath.Join(t.TempDir(), "c.xml")
	body := `<channels>
	<channel name="no id"/>
	<channel id="0" name="guild"/>
	<channel id="2"/>
	<channel id="3" name="A" enabled="no" active="0" log="yes" muted="5" conditionId="1"><vocation name="Nobody"/><vocation id="4"/></channel>
	<channel id="3" name="dup"/>
	<channel id="3" name="B" override="true"/>
	<channel id="65535" name="priv"/>
</channels>`
	_ = os.WriteFile(p, []byte(body), 0o600)
	c, w, err := LoadChannels(p, voc)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"[Warning - Chat::loadFromXml] Invalid or not specified channel id.",
		"[Warning - Chat::loadFromXml] Invalid or not specified channel id.",
		"[Warning - Chat::loadFromXml] Missing name for channel with id: 2.",
		"[Warning - Chat::parseChannelNode] Using reserved muted condition sub id (1)",
		"[Warning - Chat::loadFromXml] Wrong vocation name: Nobody",
		"[Warning - Vocations::getVocation] Vocation 4 not found.",
		"[Warning - Chat::loadFromXml] Wrong vocation id: 4",
		"[Warning - Chat::loadFromXml] Duplicated channel with id: 3.",
	}
	var got []string
	for _, x := range w {
		got = append(got, x.Msg)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	b, _ := c.Get(3)
	if b.Name != "B" || b.Flags != channelStaticFlags {
		t.Errorf("channel 3 = %+v", b)
	}
	if c.Private == nil || c.Private.Flags != channelStaticFlags {
		t.Errorf("private = %+v", c.Private)
	}
}

func TestOpenDocXMLErrorLine(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "h.xml")
	if err := os.WriteFile(bad, []byte("<houses>\n<house>\n</houses>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, w, err := LoadHouses(bad)
	if err == nil || h == nil || len(w) != 2 || w[0].Msg != "[Warning - Houses::loadFromXml] Cannot load houses file." ||
		!strings.HasPrefix(w[1].Msg, "Line: 3, Info: ") || !strings.HasSuffix(w[1].Msg, "\n") || strings.Contains(w[1].Msg, "h.xml") {
		t.Errorf("malformed: %v %v", err, w)
	}
	missing := filepath.Join(dir, "nao-existe.xml")
	_, w, err = LoadHouses(missing)
	if err == nil || len(w) != 2 || w[1].Msg != "Info: failed to load external entity \""+missing+"\"\n" {
		t.Errorf("missing: %v %v", err, w)
	}

	if _, w, err := LoadVocations(bad); err == nil || len(w) != 2 || !strings.HasPrefix(w[1].Msg, "Line: 3, Info: ") {
		t.Errorf("vocations: %v %v", err, w)
	}
}

func altered(t *testing.T, edit map[string]func(string) string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"channels.xml", "quests.xml", "stages.xml", "vocations.xml"} {
		b, err := os.ReadFile(filepath.Join(refData, "XML", name))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if f := edit[name]; f != nil {
			n := f(s)
			if n == s {
				t.Fatalf("editing %s did not change anything", name)
			}
			s = n
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func loadAll(t *testing.T, dir string, world int32) (*Channels, *Quests, *Stages, *Vocations, []Warning) {
	t.Helper()
	voc, w1, err := LoadVocations(filepath.Join(dir, "vocations.xml"))
	if err != nil {
		t.Fatal(err)
	}
	ch, w2, err := LoadChannels(filepath.Join(dir, "channels.xml"), voc)
	if err != nil {
		t.Fatal(err)
	}
	q, w3, err := LoadQuests(filepath.Join(dir, "quests.xml"))
	if err != nil {
		t.Fatal(err)
	}
	st, w4, err := LoadStages(filepath.Join(dir, "stages.xml"), true, world)
	if err != nil {
		t.Fatal(err)
	}
	return ch, q, st, voc, append(append(append(w1, w2...), w3...), w4...)
}

func TestReloadFromOriginalAndAltered(t *testing.T) {
	needRef(t)
	orig := filepath.Join(refData, "XML")
	ch0, q0, st0, voc0, w := loadAll(t, orig, 0)
	if len(w) != 0 {
		t.Fatalf("original datapack should load without warnings: %v", w)
	}

	chS, qS, stS, vocS, _ := loadAll(t, orig, 0)

	dir := altered(t, map[string]func(string) string{

		"vocations.xml": func(s string) string {
			s = strings.Replace(s, `manamultiplier="1.1" attackspeed="2000" soulmax="100" gainsoulticks="120" fromvoc="1">`,
				`manamultiplier="2.0" attackspeed="2000" soulmax="100" gainsoulticks="120" fromvoc="1">`, 1)
			i := strings.Index(s, `<vocation id="4"`)
			j := strings.Index(s[i:], "</vocation>")
			return s[:i] + s[i+j+len("</vocation>"):]
		},
		"channels.xml": func(s string) string {
			s = strings.Replace(s, `name="Trade" level="8"`, `name="Trade 2" level="9"`, 1)
			return strings.Replace(s, `<channel id="9" name="Help" logged="yes"/>`, "", 1)
		},
		"quests.xml": func(s string) string { return strings.Replace(s, "Example Quest I", "Reloaded Quest", 1) },
		"stages.xml": func(s string) string { return strings.Replace(s, `multiplier="7"`, `multiplier="9"`, 1) },
	})
	ch1, q1, st1, voc1, _ := loadAll(t, dir, 0)

	if v, ok := voc1.Lookup(1); !ok || v.FormulaMultipliers[MultiplierMana] != 2.0 {
		t.Errorf("new Sorcerer: %+v", v)
	}
	if _, ok := voc1.Lookup(4); ok {
		t.Error("Deleted Knight still exists")
	}
	if voc1.Get(1).ReqMana(10) == voc0.Get(1).ReqMana(10) {
		t.Error("ReqMana returned the same value with a different multiplier")
	}
	if c, _ := ch1.Get(6); c.Name != "Trade 2" || c.Level != 9 {
		t.Errorf("new Trade: %+v", c)
	}
	if _, ok := ch1.Get(9); ok || ch1.Len() != 7 {
		t.Errorf("deleted Help: len=%d", ch1.Len())
	}
	if q, _ := q1.ByID(1); q.Name != "Reloaded Quest" {
		t.Errorf("new quest: %+v", q)
	}
	if st1.Multiplier(1) != 9 || st1.Multiplier(9) != 6 {
		t.Errorf("new stages: %v %v", st1.Multiplier(1), st1.Multiplier(9))
	}

	if !reflect.DeepEqual(ch0, chS) || !reflect.DeepEqual(q0, qS) || !reflect.DeepEqual(st0, stS) || !reflect.DeepEqual(voc0, vocS) {
		t.Error("Old value changed after reload")
	}
	if ch0 == ch1 || q0 == q1 || st0 == st1 || voc0 == voc1 {
		t.Error("Load returned the same pointer")
	}
	if v, _ := voc0.Lookup(1); v.FormulaMultipliers[MultiplierMana] != 1.1 {
		t.Errorf("old Sorcerer: %v", v.FormulaMultipliers[MultiplierMana])
	}
	if _, ok := voc0.Lookup(4); !ok {
		t.Error("Old Knight is missing")
	}
}

func TestReloadFailures(t *testing.T) {
	needRef(t)
	orig := filepath.Join(refData, "XML")
	voc, _, _ := LoadVocations(filepath.Join(orig, "vocations.xml"))
	snap, _, _ := LoadVocations(filepath.Join(orig, "vocations.xml"))

	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	type loader func(p string) (any, []Warning, error)
	cases := []struct {
		name, file, body, cannot, malformed string
		load                                loader
	}{
		{"vocations", "vocations.xml", "<vocations>", "[Warning - Vocations::loadFromXml] Cannot load vocations file.",
			"[Error - Vocations::loadFromXml] Malformed vocations file.",
			func(p string) (any, []Warning, error) { v, w, e := LoadVocations(p); return v, w, e }},
		{"channels", "channels.xml", "<channels>", "[Warning - Chat::loadFromXml] Cannot load channels file.",
			"[Error - Chat::loadFromXml] Malformed channels file",
			func(p string) (any, []Warning, error) { v, w, e := LoadChannels(p, voc); return v, w, e }},
		{"quests", "quests.xml", "<quests>", "[Warning - Quests::loadFromXml] Cannot load quests file.",
			"[Error - Quests::loadFromXml] Malformed quests file.",
			func(p string) (any, []Warning, error) { v, w, e := LoadQuests(p); return v, w, e }},
		{"stages", "stages.xml", "<stages>", "[Warning - Game::loadExperienceStages] Cannot load stages file.",
			"[Error - Game::loadExperienceStages] Malformed stages file",
			func(p string) (any, []Warning, error) { v, w, e := LoadStages(p, true, 0); return v, w, e }},
	}
	for _, c := range cases {

		got, w, err := c.load(write(c.file, c.body))
		if err == nil || !reflect.ValueOf(got).IsNil() || len(w) != 2 || w[0].Msg != c.cannot || !strings.HasPrefix(w[1].Msg, "Line: ") {
			t.Errorf("malformed %s: %v %v %v", c.name, got, w, err)
		}

		got, w, err = c.load(write(c.file, "<other/>"))
		if err == nil || !reflect.ValueOf(got).IsNil() || len(w) != 1 || w[0].Msg != c.malformed {
			t.Errorf("%s with wrong root: %v %v %v", c.name, got, w, err)
		}

		got, w, err = c.load(filepath.Join(dir, "nao-existe.xml"))
		if err == nil || !reflect.ValueOf(got).IsNil() || len(w) != 2 || w[0].Msg != c.cannot {
			t.Errorf("%s missing: %v %v %v", c.name, got, w, err)
		}
	}
	if !reflect.DeepEqual(voc, snap) {
		t.Error("Failed loads modified the old value")
	}

	again, _, err := LoadVocations(filepath.Join(orig, "vocations.xml"))
	if err != nil || !reflect.DeepEqual(again, snap) {
		t.Errorf("read after failure: %v", err)
	}
}

func TestReloadConcurrent(t *testing.T) {
	needRef(t)
	orig := filepath.Join(refData, "XML")
	wantCh, wantQ, wantSt, wantVoc, _ := loadAll(t, orig, 0)
	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				voc, _, e1 := LoadVocations(filepath.Join(orig, "vocations.xml"))
				ch, _, e2 := LoadChannels(filepath.Join(orig, "channels.xml"), voc)
				q, _, e3 := LoadQuests(filepath.Join(orig, "quests.xml"))
				st, _, e4 := LoadStages(filepath.Join(orig, "stages.xml"), true, 0)
				if e1 != nil || e2 != nil || e3 != nil || e4 != nil ||
					!reflect.DeepEqual(voc, wantVoc) || !reflect.DeepEqual(ch, wantCh) ||
					!reflect.DeepEqual(q, wantQ) || !reflect.DeepEqual(st, wantSt) {
					errs <- "value differed during concurrent reload"
					return
				}
			}
		}()
	}
	wg.Wait()
	select {
	case m := <-errs:
		t.Fatal(m)
	default:
	}
}

func TestReloadStagesDisabled(t *testing.T) {
	s, w, err := LoadStages("/nao/existe/stages.xml", false, 0)
	if err != nil || w != nil || s == nil || len(s.Ranges()) != 0 || s.LastStageLevel() != 0 {
		t.Errorf("disabled: %v %v %v", s, w, err)
	}
}

func TestZeroValuesAreEmpty(t *testing.T) {
	c := &Channels{}
	if c.Len() != 0 || len(c.All()) != 0 || c.Private != nil || c.PartyName != "" {
		t.Errorf("Channels{}: %d %v", c.Len(), c.All())
	}
	if _, ok := c.Get(2); ok {
		t.Error("Channels{}.Get(2)")
	}
	q := &Quests{}
	if q.Len() != 0 || len(q.All()) != 0 {
		t.Errorf("Quests{}: %d", q.Len())
	}
	if _, ok := q.ByID(1); ok {
		t.Error("Quests{}.ByID(1)")
	}
}

func TestLoadGameServers(t *testing.T) {
	path := writeGameServersXML(t, `<world:servers xmlns:world="urn:world">
		<unrelated><server id="90"/></unrelated>
		<server name="no ID" xmlns:id="urn:ignored"/>
		<server id="-1"/>
		<server id="4294967295" name="duplicate"/>
		<server id="0" name="" versionMin="bad" versionMax="-2" address="" ip="127.0.0.1" port="65536"/>
		<world:server world:id="2" id="3" name="Café" versionMin="850" versionMax="860" ip="0177.0x1" port="7172"/>
	</world:servers>`)

	catalog, warnings, err := LoadGameServers(path)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Len() != 3 {
		t.Fatalf("Len = %d, want 3", catalog.Len())
	}
	for _, want := range []GameServer{
		{ID: 4294967295, Name: "Server #4294967295", Address: "localhost", IPv4: [4]byte{255, 255, 255, 255}, VersionMin: 860, VersionMax: 860, Port: 7171},
		{ID: 0, Name: "", Address: "", IPv4: [4]byte{255, 255, 255, 255}, VersionMin: 0, VersionMax: 4294967294, Port: 65536},
		{ID: 2, Name: "Caf\xe9", Address: "0177.0x1", IPv4: [4]byte{127, 0, 0, 1}, VersionMin: 850, VersionMax: 860, Port: 7172},
	} {
		if got, ok := catalog.Lookup(want.ID); !ok || got != want {
			t.Errorf("Lookup(%d) = %+v, %t, want %+v", want.ID, got, ok, want)
		}
	}
	if _, ok := catalog.Lookup(90); ok {
		t.Error("accepted a server outside the root's direct children")
	}
	wantWarnings := []Warning{
		{Msg: "[Error - GameServers::loadFromXml] Missing id, skipping"},
		{Msg: "[Warning - GameServers::loadFromXml] Missing name for server 4294967295, using default"},
		{Msg: "[Warning - GameServers::loadFromXml] Missing versionMin for server 4294967295, using default"},
		{Msg: "[Warning - GameServers::loadFromXml] Missing versionMax for server 4294967295, using default"},
		{Msg: "[Warning - GameServers::loadFromXml] Missing address for server 4294967295, using default"},
		{Msg: "[Warning - GameServers::loadFromXml] Missing port for server 4294967295, using default"},
		{Msg: "[Error - GameServers::loadFromXml] Duplicate server id 4294967295, skipping"},
	}
	if !slices.Equal(warnings, wantWarnings) {
		t.Errorf("warnings = %q, want %q", warnings, wantWarnings)
	}
}

func TestLoadGameServersDTDLocalDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, dtd, attributes string
		wantID                uint32
	}{
		{"local default", `<!ATTLIST server id CDATA "3">`, "", 3},
		{"qualified default ignored", `<!ATTLIST w:server id CDATA "3">`, "", 0},
		{"conflicting defaults", `<!ATTLIST server id CDATA "3"><!ATTLIST w:server id CDATA "4">`, "", 3},
		{"explicit attribute wins", `<!ATTLIST server id CDATA "3"><!ATTLIST w:server id CDATA "4">`, ` w:id="5"`, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<!DOCTYPE servers [` + tc.dtd + `]><servers xmlns:w="urn:w"><w:server` + tc.attributes + `/></servers>`
			catalog, warnings, err := LoadGameServers(writeGameServersXML(t, body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantID == 0 {
				want := []Warning{{Msg: "[Error - GameServers::loadFromXml] Missing id, skipping"}}
				if catalog.Len() != 0 || !slices.Equal(warnings, want) {
					t.Errorf("Len = %d, warnings = %q, want empty and %q", catalog.Len(), warnings, want)
				}
				return
			}
			if _, ok := catalog.Lookup(tc.wantID); catalog.Len() != 1 || !ok {
				t.Errorf("Len = %d, contains id %d = %t, want one entry with that id", catalog.Len(), tc.wantID, ok)
			}
		})
	}
}

func TestLoadGameServersDTDEncoding(t *testing.T) {
	body := "<?xml version=\"1.0\" encoding=\"windows-1252\"?>\n" +
		"<!-- <!DOCTYPE servers [<!ATTLIST server id CDATA '99'>]> -->\n" +
		"<?\xe9t\xe9 note?>\n" +
		"<!DOCTYPE servers [<!ATTLIST server id CDATA '3' name CDATA 'Caf\xe9'>]>\n" +
		`<servers xmlns:w="urn:w"><w:server/></servers>`
	catalog, _, err := LoadGameServers(writeGameServersXML(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := catalog.Lookup(3); catalog.Len() != 1 || !ok || got.Name != "Caf\xe9" {
		t.Errorf("Len = %d, Lookup(3) = %+v, %t, want one entry with the Latin-1 name", catalog.Len(), got, ok)
	}
}

func TestLoadGameServersNamespaces(t *testing.T) {
	type testCase struct {
		name, body     string
		wantID         bool
		wantsError     bool
		wantNoWarnings bool
	}
	cases := []testCase{
		{name: "undeclared element", body: `<servers><w:server id="5"/></servers>`, wantNoWarnings: true},
		{name: "undeclared root", body: `<w:servers><server id="5"/></w:servers>`, wantsError: true},
		{name: "undeclared attribute", body: `<servers><server w:id="5"/></servers>`},
		{name: "inherited declaration", body: `<servers xmlns:w="urn:w"><w:server w:id="5"/></servers>`, wantID: true},
		{name: "declaration on child", body: `<servers><w:server xmlns:w="urn:w" w:id="5"/></servers>`, wantID: true},
		{name: "invalid empty declaration", body: `<servers><w:server xmlns:w="" id="5"/></servers>`},
		{name: "invalid empty declaration with ancestor", body: `<servers xmlns:w="urn:w"><w:server xmlns:w="" w:id="5"/></servers>`, wantID: true},
		{name: "DTD declaration", body: `<!DOCTYPE servers [<!ATTLIST w:server xmlns:w CDATA "urn:w">]><servers><w:server w:id="5"/></servers>`, wantID: true},
		{name: "DTD declaration on root", body: `<!DOCTYPE w:servers [<!ATTLIST w:servers xmlns:w CDATA "urn:w">]><w:servers><w:server w:id="5"/></w:servers>`, wantID: true},
		{name: "invalid explicit declaration with DTD default", body: `<!DOCTYPE servers [<!ATTLIST w:server xmlns:w CDATA "urn:w">]><servers><w:server xmlns:w="" w:id="5"/></servers>`, wantID: true},
		{name: "implicit xml binding", body: `<servers><xml:server xml:id="5"/></servers>`, wantID: true},
		{name: "reserved XML URI", body: `<servers xmlns:w="http://www.w3.org/XML/1998/namespace"><w:server id="5"/></servers>`},
		{name: "reserved xmlns prefix", body: `<servers xmlns:xmlns="urn:w"><xmlns:server id="5"/></servers>`},
		{name: "DTD binds xmlns prefix", body: `<!DOCTYPE servers [<!ATTLIST xmlns:server xmlns:xmlns CDATA "urn:w">]><servers><xmlns:server id="5"/></servers>`, wantID: true},
		{name: "empty child DTD blocks inherited element prefix", body: `<!DOCTYPE servers [<!ATTLIST w:server xmlns:w CDATA "">]><servers xmlns:w="urn:w"><w:server w:id="5"/></servers>`},
		{name: "empty child DTD permits attribute prefix", body: `<!DOCTYPE servers [<!ATTLIST server xmlns:w CDATA "">]><servers><server w:id="5"/></servers>`, wantID: true},
		{name: "empty root DTD keeps qualified root name", body: `<!DOCTYPE w:servers [<!ATTLIST w:servers xmlns:w CDATA "">]><w:servers><server id="5"/></w:servers>`, wantsError: true},
		{name: "child binding stays within that child", body: `<servers><w:server xmlns:w="urn:w" id="5"/><w:server id="6"/></servers>`, wantID: true},
		{name: "attribute and element prefixes resolve separately", body: `<!DOCTYPE servers [<!ATTLIST w:server xmlns:x CDATA "">]><servers xmlns:w="urn:w"><w:server x:id="5"/></servers>`, wantID: true},
	}
	for _, namespace := range []struct {
		name, uri       string
		allowedExplicit bool
	}{
		{"XML URI", "http://www.w3.org/XML/1998/namespace", false},
		{"XMLNS URI", "http://www.w3.org/2000/xmlns/", false},
		{"ordinary URI", "urn:w", true},
	} {
		decl := `xmlns:w="` + namespace.uri + `"`
		cases = append(cases,
			testCase{name: namespace.name + " in DTD", body: `<!DOCTYPE servers [<!ATTLIST w:server xmlns:w CDATA "` + namespace.uri + `">]><servers><w:server id="5"/></servers>`, wantID: true},
			testCase{name: namespace.name + " on child", body: `<servers><w:server ` + decl + ` id="5"/></servers>`, wantID: namespace.allowedExplicit},
			testCase{name: namespace.name + " on root", body: `<servers ` + decl + `><w:server id="5"/></servers>`, wantID: namespace.allowedExplicit},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeGameServersXML(t, tc.body)
			catalog, warnings, err := LoadGameServers(path)
			if tc.wantsError {
				var xmlErr *tools.XMLError
				if catalog != nil || !errors.As(err, &xmlErr) || xmlErr.Path != path || xmlErr.Line != 1 {
					t.Fatalf("LoadGameServers() = %v, %v, want wrong-root error at %s:1", catalog, err, path)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, gotID := catalog.Lookup(5)
			wantLen := 0
			if tc.wantID {
				wantLen = 1
			}
			if catalog.Len() != wantLen || gotID != tc.wantID {
				t.Errorf("Len = %d, contains ID 5 = %t, want %d and %t", catalog.Len(), gotID, wantLen, tc.wantID)
			}
			if tc.wantNoWarnings && len(warnings) != 0 {
				t.Errorf("warnings = %q, want none for an ignored element", warnings)
			}
		})
	}
}

func TestLoadGameServersErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		warning     string
		numWarnings int
	}{
		{"wrong root", "<?xml version=\"1.0\"?>\n<worlds/>", "[Error - GameServers::loadFromXml] Malformed servers file.", 1},
		{"malformed xml", "<servers>\n<server></servers>", "[Warning - GameServers::loadFromXml] Cannot load servers file.", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeGameServersXML(t, tc.body)
			got, warnings, err := LoadGameServers(path)
			var xmlErr *tools.XMLError
			if got != nil || !errors.As(err, &xmlErr) || xmlErr.Path != path || xmlErr.Line != 2 {
				t.Fatalf("LoadGameServers() = %v, %v, want nil and a diagnostic at %s:2", got, err, path)
			}
			if len(warnings) != tc.numWarnings || warnings[0].Msg != tc.warning {
				t.Errorf("unexpected warnings: %q", warnings)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "servers.xml")
		got, warnings, err := LoadGameServers(path)
		if got != nil || !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), path) {
			t.Fatalf("LoadGameServers() = %v, %v, want file error for %s", got, err, path)
		}
		if len(warnings) != 2 || warnings[0].Msg != "[Warning - GameServers::loadFromXml] Cannot load servers file." {
			t.Errorf("unexpected warnings: %q", warnings)
		}
	})
}

func TestLoadGameServersOriginal(t *testing.T) {
	needRef(t)
	catalog, warnings, err := LoadGameServers(filepath.Join(refData, "XML", "servers.xml"))
	if err != nil || len(warnings) != 0 {
		t.Fatalf("warnings = %v, error = %v", warnings, err)
	}
	want := GameServer{ID: 0, Name: "Example", Address: "127.0.0.1", IPv4: [4]byte{127, 0, 0, 1}, VersionMin: 860, VersionMax: 860, Port: 7171}
	if got, ok := catalog.Lookup(0); catalog.Len() != 1 || !ok || got != want {
		t.Fatalf("Len = %d, Lookup(0) = %+v, %t, want one entry %+v", catalog.Len(), got, ok, want)
	}
}

func TestLoadGameServersIPv4(t *testing.T) {
	invalid := [4]byte{255, 255, 255, 255}
	for _, tc := range []struct {
		address string
		want    [4]byte
	}{
		{"127.1", [4]byte{127, 0, 0, 1}},
		{"0177.0x1", [4]byte{127, 0, 0, 1}},
		{"1.0xff.0xffff", [4]byte{1, 255, 255, 255}},
		{"0x7f000001", [4]byte{127, 0, 0, 1}},
		{"127.1 trailing text", [4]byte{127, 0, 0, 1}},
		{"0", [4]byte{}},
		{" 127.1", invalid},
		{"0b1", invalid},
		{"08", invalid},
		{"0x", invalid},
		{"1.2.3.256", invalid},
		{"4294967296", invalid},
		{"1.2.3.4.5", invalid},
		{"localhost", invalid},
	} {
		if got := gameServerIPv4(tc.address); got != tc.want {
			t.Errorf("inet_addr(%q) = %v, want %v", tc.address, got, tc.want)
		}
	}
}

func writeGameServersXML(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.xml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestChannelLimitsAndNilVocations(t *testing.T) {
	p := filepath.Join(t.TempDir(), "channels.xml")
	body := `<channels>
	<channel id="2" name="Trade" muted="2147483"><vocation name="Knight"/><vocation id="1"/></channel>
	<channel id="3" name="Support" muted="2147484"/>
	<channel id="4" name="World" muted="-1"/>
	<channel id="5" name="News" muted="4294967296"/>
	<channel id="65534" name="Last ordinary channel"/>
	<channel id="65535" name="Private channel"/>
	<channel id="65536" name="Too high"/>
	<channel id="4294967298" name="Too high even for 32 bits" override="true"/>
</channels>`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	channels, warnings, err := LoadChannels(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if channels.Len() != 5 || channels.Private == nil || channels.Private.Name != "Private channel" {
		t.Fatalf("channel IDs: %v", channels.All())
	}
	for id, want := range map[uint16]int32{2: 2147483000, 3: math.MaxInt32, 4: 0, 5: math.MaxInt32} {
		channel, ok := channels.Get(id)
		if !ok || channel.MutedTicks != want {
			t.Errorf("channel %d: %+v, want %d ms", id, channel, want)
		}
	}
	trade, _ := channels.Get(2)
	if trade == nil || trade.Name != "Trade" || len(trade.Vocations) != 0 {
		t.Errorf("Trade: %+v", trade)
	}
	want := []string{"Wrong vocation name: Knight", "Vocation 1 not found.",
		"Wrong vocation id: 1", "Invalid or not specified channel id", "Invalid or not specified channel id"}
	if len(warnings) != len(want) {
		t.Fatalf("warnings: %v", warnings)
	}
	for i, msg := range want {
		if !strings.Contains(warnings[i].Msg, msg) {
			t.Errorf("warning %d: %q, want %q", i, warnings[i].Msg, msg)
		}
	}
}
