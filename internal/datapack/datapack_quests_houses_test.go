// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func TestQuests(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "quests.xml")
	q, w, err := LoadQuests(path)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	root := readEls(t, path)
	wantQ := root.kids("quest")
	if q.Len() != len(wantQ) || q.Len() != 1 {
		t.Fatalf("quests = %d, file %d", q.Len(), len(wantQ))
	}
	quest, ok := q.ByID(1)
	if !ok || quest.Name != "Example Quest I" || quest.StorageID != 30031 || quest.StorageValue != 1 || len(quest.Missions) != 2 {
		t.Fatalf("quest = %+v", quest)
	}
	m := quest.Missions[0]
	if m.Name != "The head of Kiper" || m.StorageID != 1001 || m.StartValue != 1 || m.EndValue != 3 || len(m.States) != 3 || m.States[2] != "Give his head to Talaturen!" {
		t.Errorf("mission 1 = %+v", m)
	}

	if d := m.Description("2"); d != "Kill Kiper!" {
		t.Errorf("Description(2) = %q", d)
	}
	if d := m.Description("3"); d != "Take the medal you got from Talaturen to Ruly!" {
		t.Errorf("Description(3) = %q", d)
	}
	if d := m.Description("0"); !strings.HasPrefix(d, "Couldn't retrieve") {
		t.Errorf("Description(0) = %q", d)
	}
	if m.DisplayName(true) != "The head of Kiper (completed)" || m.DisplayName(false) != "The head of Kiper" {
		t.Error("DisplayName")
	}
	if _, ok := q.ByID(7); ok {
		t.Error("ByID(7)")
	}
}

func TestQuestParsingDetails(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "q.xml")
	body := `<quests>
	<quest name="A"><mission name="m" state="fixed |STATE|" storageId="9" startValue="1" endValue="2"><missionstate id="1" description="ignored"/></mission></quest>
	<quest id="10" name="B" storageId="5" storageValue="3"><mission description="d"><missionstate description="x"/></mission><mission><missionstate description="x"/></mission></quest>
	<quest name="C"/>
</quests>`
	_ = os.WriteFile(p, []byte(body), 0o600)
	q, w, err := LoadQuests(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(w) != 1 || w[0].Msg != "[Warning - Quests::parseQuestNode] Missing missionId for mission state" {
		t.Errorf("warnings = %v", w)
	}
	all := q.All()

	if all[0].ID != 1 || all[1].ID != 10 || all[2].ID != 11 {
		t.Errorf("ids = %d %d %d", all[0].ID, all[1].ID, all[2].ID)
	}
	if all[1].StorageID != 5 || all[1].StorageValue != 3 {
		t.Errorf("B = %+v", all[1])
	}
	a := all[0].Missions[0]
	if len(a.States) != 0 || a.Description("7") != "fixed 7" {
		t.Errorf("main state: %+v %q", a, a.Description("7"))
	}
}

func TestQuestMissingStateChangesCompletedDescriptionUntilReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.xml")
	const xml = `<quests><quest>
		<mission startvalue="1" endvalue="4">
			<missionstate id="0" description="first |STATE|"/>
		</mission>
		<mission startvalue="1" endvalue="4">
			<missionstate id="3" description="final |STATE|"/>
		</mission>
	</quest></quests>`
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	quests, warnings, err := LoadQuests(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("load: %v, warnings %v", err, warnings)
	}
	missions := quests.All()[0].Missions
	for _, tc := range []struct {
		mission     *Mission
		value, want string
	}{
		{missions[0], "4", "first 4"},
		{missions[0], "3", ""},
		{missions[0], "4", ""},
		{missions[0], "1", "first 1"},
		{missions[1], "3", ""},
		{missions[1], "4", "final 4"},
	} {
		if got := tc.mission.Description(tc.value); got != tc.want {
			t.Errorf("Description(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}
	reloaded, warnings, err := ReloadQuests(path, quests)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("reload: %v, warnings %v", err, warnings)
	}
	if got := reloaded.All()[0].Missions[0].Description("4"); got != "first 4" {
		t.Errorf("description after reload = %q", got)
	}
}

func TestQuestIDsSurviveReload(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "XML", "quests.xml")
	q1, w, err := LoadQuests(path)
	if err != nil || len(w) != 0 || q1.Len() != 1 || q1.All()[0].ID != 1 || q1.LastID() != 2 {
		t.Fatalf("initial load: %v %v len %d lastID %d", err, w, q1.Len(), q1.LastID())
	}
	q2, w, err := ReloadQuests(path, q1)
	if err != nil || len(w) != 0 || q2.Len() != 1 || q2.All()[0].ID != 2 || q2.LastID() != 3 {
		t.Fatalf("first reload: %v %v lastID %d", err, w, q2.LastID())
	}
	if _, ok := q2.ByID(1); ok {
		t.Error("ID 1 from the previous list still opens the quest")
	}
	if q, ok := q2.ByID(2); !ok || q.Name != "Example Quest I" || len(q.Missions) != 2 {
		t.Errorf("ByID(2) = %+v %v", q, ok)
	}
	q3, _, err := ReloadQuests(path, q2)
	if err != nil || q3.All()[0].ID != 3 || q3.LastID() != 4 {
		t.Fatalf("second reload: %v ID %d lastID %d", err, q3.All()[0].ID, q3.LastID())
	}

	if q1.All()[0].ID != 1 || q1.LastID() != 2 || q2.All()[0].ID != 2 {
		t.Error("Reload modified the previous list")
	}
}

func TestQuestReloadFailureKeepsCounter(t *testing.T) {
	needRef(t)
	good := filepath.Join(refData, "XML", "quests.xml")
	q1, _, _ := LoadQuests(good)
	q2, _, _ := ReloadQuests(good, q1)
	dir := t.TempDir()
	broken := filepath.Join(dir, "quests.xml")
	for name, body := range map[string]string{"malformed": "<quests>", "wrong root": "<other/>"} {
		if err := os.WriteFile(broken, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		empty, w, err := ReloadQuests(broken, q2)
		if err == nil || empty == nil || empty.Len() != 0 || empty.LastID() != 3 || len(w) == 0 {
			t.Fatalf("%s: %v %v %v", name, empty, w, err)
		}
		again, _, err := ReloadQuests(good, empty)
		if err != nil || again.All()[0].ID != 3 || again.LastID() != 4 {
			t.Fatalf("%s: after failure %v, ID %d, lastID %d", name, err, again.All()[0].ID, again.LastID())
		}
	}
	miss, w, err := ReloadQuests(filepath.Join(dir, "nao-existe.xml"), q2)
	if err == nil || miss == nil || miss.Len() != 0 || miss.LastID() != 3 || len(w) != 2 || w[0].Msg != "[Warning - Quests::loadFromXml] Cannot load quests file." {
		t.Errorf("missing file: %v %v %v", miss, w, err)
	}

	if q, _, err := LoadQuests(filepath.Join(dir, "nao-existe.xml")); err == nil || q != nil {
		t.Errorf("LoadQuests with a missing file: %v %v", q, err)
	}
	first, _, err := ReloadQuests(good, nil)
	if err != nil || first.All()[0].ID != 1 || first.LastID() != 2 {
		t.Errorf("reload without a previous list: %v", err)
	}
	if (&Quests{}).LastID() != 1 || (*Quests)(nil).LastID() != 1 {
		t.Error("Zero value and nil should use the initial m_lastId of 1")
	}
}

func TestQuestExplicitIDsAcrossReload(t *testing.T) {
	run := func(t *testing.T, ids []string, start uint16, want [][2]uint16) {
		t.Helper()
		var b strings.Builder
		b.WriteString("<quests>")
		for i, id := range ids {
			attr := ""
			if id != "" {
				attr = ` id="` + id + `"`
			}
			b.WriteString(`<quest` + attr + ` name="q` + strconv.Itoa(i) + `"/>`)
		}
		b.WriteString("</quests>")
		path := filepath.Join(t.TempDir(), "quests.xml")
		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		prev := &Quests{lastID: start, hasID: true}
		q, _, err := ReloadQuests(path, prev)
		if err != nil {
			t.Fatal(err)
		}
		for i, x := range q.All() {
			if x.ID != want[i][0] {
				t.Errorf("start %d, quest %d (id=%q): ID %d, want %d", start, i, ids[i], x.ID, want[i][0])
			}
		}
		if q.LastID() != want[len(want)-1][1] {
			t.Errorf("start %d: final m_lastId %d, want %d", start, q.LastID(), want[len(want)-1][1])
		}
	}

	run(t, []string{"", "10", "", "5"}, 1, [][2]uint16{{1, 2}, {10, 11}, {11, 12}, {5, 13}})
	run(t, []string{"", "10", "", "5"}, 13, [][2]uint16{{13, 14}, {10, 15}, {15, 16}, {5, 17}})

	run(t, []string{"70000", ""}, 1, [][2]uint16{{4464, 4465}, {4465, 4466}})

	run(t, []string{"-1", "", "7", ""}, 1, [][2]uint16{{65535, 0}, {0, 1}, {7, 8}, {8, 9}})

	run(t, []string{"7", ""}, 0, [][2]uint16{{0, 1}, {1, 2}})

	run(t, []string{"0", ""}, 5, [][2]uint16{{0, 6}, {6, 7}})
}

func TestHouses(t *testing.T) {
	needRef(t)
	path := filepath.Join(refData, "world", "forgotten-house.xml")
	h, w, err := LoadHouses(path)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	want := readEls(t, path).kids("house")
	if len(h.List) != len(want) || len(want) != 110 {
		t.Fatalf("houses = %d, file %d", len(h.List), len(want))
	}
	for i, e := range want {
		d := h.List[i]
		if d.Name != e.Attr["name"] || float64(d.ID) != num(t, e.Attr["houseid"]) || float64(d.TownID) != num(t, e.Attr["townid"]) ||
			float64(d.Size) != num(t, e.Attr["size"]) || float64(d.Rent) != num(t, e.Attr["rent"]) ||
			float64(d.Entry.X) != num(t, e.Attr["entryx"]) || float64(d.Entry.Y) != num(t, e.Attr["entryy"]) || float64(d.Entry.Z) != num(t, e.Attr["entryz"]) {
			t.Errorf("house %d: %+v vs %v", i, d, e.Attr)
		}
	}
	d, _ := h.ByID(1)
	if d.Name != "Rhyves Flats 14" || d.Entry != (position.Position{X: 167, Y: 361, Z: 6}) || d.TownID != 2 || d.Size != 14 || d.Guild || d.HasGuild ||
		d.SyncFlags != HouseSyncName|HouseSyncTown|HouseSyncSize|HouseSyncPrice|HouseSyncRent {
		t.Errorf("house 1 = %+v", d)
	}
	if pr, rt := d.PriceAndRent(14, HousePricing{PricePerSquare: 1000}); pr != 14000 || rt != 0 {
		t.Errorf("price = %d/%d", pr, rt)
	}
	d2 := &HouseDef{Rent: 300}
	if pr, rt := d2.PriceAndRent(10, HousePricing{PricePerSquare: 1000, RentAsPrice: true}); pr != 300 || rt != 300 {
		t.Errorf("rentAsPrice = %d/%d", pr, rt)
	}
	if pr, rt := d2.PriceAndRent(10, HousePricing{PricePerSquare: 1000, PriceAsRent: true}); pr != 10000 || rt != 10000 {
		t.Errorf("priceAsRent = %d/%d", pr, rt)
	}
	if ParseRentPeriod("Monthly") != RentPeriodMonthly || ParseRentPeriod("never") != RentPeriodNever || ParseRentPeriod("x") != RentPeriodNever || ParseRentPeriod("DAILY") != RentPeriodDaily {
		t.Error("ParseRentPeriod")
	}
}

func TestHouseParsingDetails(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "h.xml")
	_ = os.WriteFile(p, []byte(`<houses><house houseid="5" guildhall="yes"/><other/><house houseid="6" entryx="1" entryy="2" name="N"/></houses>`), 0o600)
	h, w, err := LoadHouses(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(w) != 1 || w[0].Msg != "[Warning - Houses::loadFromXml] House entry not set for: Forgotten headquarter (Flat 1, Area 42) (5)" {
		t.Errorf("warnings = %v", w)
	}
	a, _ := h.ByID(5)
	if !a.Guild || !a.HasGuild || a.SyncFlags != HouseSyncPrice|HouseSyncRent|HouseSyncGuild {
		t.Errorf("house 5 = %+v", a)
	}
	_ = os.WriteFile(p, []byte(`<houses><house name="missing ID"/></houses>`), 0o600)
	_, w, err = LoadHouses(p)
	var ce *XMLContentError
	if err == nil || len(w) != 1 || w[0].Msg != "[Error - Houses::loadFromXml] Could not read houseId" {
		t.Errorf("missing houseid: %v %v", err, w)
	}
	_ = ce
}

func TestHousesRepeatedID(t *testing.T) {
	p := filepath.Join(t.TempDir(), "h.xml")
	xml := `<houses>` +
		`<house houseid="5" name="Alpha" townid="3" size="9" guildhall="yes" rent="70" entryx="10" entryy="20" entryz="7"/>` +
		`<house houseid="6"/>` +
		`<house houseid="5" rent="0"/>` +
		`<house houseid="5" name="Beta"/>` +
		`<house houseid="5" entryx="1" entryy="1"/>` +
		`</houses>`
	if err := os.WriteFile(p, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	h, w, err := LoadHouses(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"[Warning - Houses::loadFromXml] House entry not set for: " + HouseDefaultName + " (6)",
		"[Warning - Houses::loadFromXml] House entry not set for: Alpha (5)",
		"[Warning - Houses::loadFromXml] House entry not set for: Alpha (5)",
	}
	if len(w) != len(want) {
		t.Fatalf("warnings = %v", w)
	}
	for i := range want {
		if w[i].Msg != want[i] {
			t.Errorf("warning %d = %q, want %q", i, w[i].Msg, want[i])
		}
	}
	if len(h.List) != 2 || h.List[0].ID != 5 || h.List[1].ID != 6 {
		t.Fatalf("list contains %d houses", len(h.List))
	}
	a, _ := h.ByID(5)
	if a.Name != "Beta" || !a.HasName || a.TownID != 3 || a.Size != 9 || !a.Guild || a.Rent != 0 ||
		a.Entry != (position.Position{X: 1, Y: 1}) || a.SyncFlags != HouseSyncPrice|HouseSyncRent {
		t.Errorf("house 5 = %+v", a)
	}
}

func TestLoadHouseNodesFileOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "h.xml")
	xml := `<houses>
		<house houseid="5" name="Alpha" townid="3" size="9" guildhall="yes" rent="-1" entryx="-1" entryy="20" entryz="65543"/>
		<ignore/>
		<house houseid="99"/>
		<house houseid="5" name="Beta" rent="0" entryx="65536" entryz="0"/>
		<house name="missing ID"/>
		<house houseid="6"/>
	</houses>`
	if err := os.WriteFile(p, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	nodes, warns, err := LoadHouseNodes(p)
	var ce *XMLContentError
	if !errors.As(err, &ce) || ce.Path != p || ce.Line != 6 || len(warns) != 1 ||
		warns[0].Msg != "[Error - Houses::loadFromXml] Could not read houseId" {
		t.Fatalf("error = %v, warnings = %v", err, warns)
	}
	want := []HouseNode{
		{
			HouseDef: HouseDef{
				ID: 5, Name: "Alpha", TownID: 3, Size: 9, Guild: true, Rent: ^uint32(0),
				Entry: position.New(65535, 20, 7), HasName: true, HasTown: true, HasSize: true, HasGuild: true,
				SyncFlags: HouseSyncName | HouseSyncTown | HouseSyncSize | HouseSyncGuild | HouseSyncPrice | HouseSyncRent,
			},
			HasEntryX: true, HasEntryY: true, HasEntryZ: true, HasRent: true,
		},
		{HouseDef: HouseDef{ID: 99, SyncFlags: HouseSyncPrice | HouseSyncRent}},
		{
			HouseDef:  HouseDef{ID: 5, Name: "Beta", HasName: true, SyncFlags: HouseSyncName | HouseSyncPrice | HouseSyncRent},
			HasEntryX: true, HasEntryZ: true, HasRent: true,
		},
	}
	if len(nodes) != len(want) {
		t.Fatalf("nodes = %+v", nodes)
	}
	for i := range want {
		if nodes[i] != want[i] {
			t.Errorf("node %d = %+v, want %+v", i, nodes[i], want[i])
		}
	}
}

func TestHousesMissingHouseIDKeepsPrevious(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "h.xml")
	xml := `<houses><house houseid="1" name="A" entryx="1" entryy="1"/><house houseid="2" name="B" entryx="2" entryy="2"/><house name="missing ID"/><house houseid="9"/></houses>`
	if err := os.WriteFile(p, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	h, w, err := LoadHouses(p)
	var ce *XMLContentError
	if !errors.As(err, &ce) || ce.Msg != "Could not read houseId" || len(w) != 1 || w[0].Msg != "[Error - Houses::loadFromXml] Could not read houseId" {
		t.Fatalf("error = %v, warnings = %v", err, w)
	}
	if h == nil || len(h.List) != 2 || h.List[0].Name != "A" || h.List[1].Name != "B" {
		t.Fatalf("houses parsed before the error were lost: %+v", h)
	}
	if _, ok := h.ByID(9); ok {
		t.Error("House after the error should be absent")
	}
	for _, bad := range []string{filepath.Join(dir, "nao-existe.xml"), func() string {
		q := filepath.Join(dir, "ruim.xml")
		_ = os.WriteFile(q, []byte("<houses><house"), 0o600)
		return q
	}()} {
		h, _, err := LoadHouses(bad)
		if err == nil || h == nil || len(h.List) != 0 {
			t.Errorf("%s: %v %+v", bad, err, h)
		}
	}
}

func TestReloadHousePriceOracle(t *testing.T) {
	f, err := os.Open("testdata/houseprice.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n, compared := 0, 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var tiles, curPrice, curRent, wantPrice, wantRent uint32
		var sq int32
		var e, fl int
		if _, err := fmt.Sscan(sc.Text(), &tiles, &sq, &curPrice, &curRent, &e, &fl, &wantPrice, &wantRent); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		n++
		p := HousePricing{PricePerSquare: sq, RentAsPrice: e == 1, PriceAsRent: fl == 1}
		// Keep the C++ oracle for cases outside the range and rent fixes.
		if sq < 0 || uint64(tiles)*uint64(sq) > math.MaxUint32 ||
			(p.RentAsPrice && (curRent != 0) != (!p.PriceAsRent && curPrice != curRent)) {
			continue
		}
		compared++
		price, rent := ReloadHousePrice(tiles, curPrice, curRent, p)
		if price != wantPrice || rent != wantRent {
			t.Fatalf("%q: Go %d %d", sc.Text(), price, rent)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 1080 || compared == 0 {
		t.Fatalf("%d lines, %d compared with the reference", n, compared)
	}
}

func TestReloadHousePriceBranches(t *testing.T) {
	p := HousePricing{PricePerSquare: 2000, RentAsPrice: true}
	if pr, rt := ReloadHousePrice(10, 5000, 5000, p); pr != 5000 || rt != 5000 {
		t.Errorf("price equals rent: %d %d", pr, rt)
	}
	if pr, rt := ReloadHousePrice(10, 9000, 5000, p); pr != 5000 || rt != 5000 {
		t.Errorf("price differs from rent: %d %d", pr, rt)
	}
	p.PriceAsRent = true
	if pr, rt := ReloadHousePrice(10, 9000, 5000, p); pr != 5000 || rt != 5000 {
		t.Errorf("priceAsRent: %d %d", pr, rt)
	}

	p.PriceAsRent = false
	if pr, rt := ReloadHousePrice(10, 9000, 0, p); pr != 20000 || rt != 0 {
		t.Errorf("rent 0: %d %d", pr, rt)
	}
	if !HousePriceChanged(1000, 2000) || HousePriceChanged(-1, -1) || !HousePriceChanged(-1, 0) {
		t.Error("HousePriceChanged")
	}
	if HousePriceChanged(0, 0) {
		t.Error("equal")
	}
}

func TestHousePriceRange(t *testing.T) {
	house := HouseDef{}
	for _, tc := range []struct {
		tiles uint32
		sq    int32
		want  uint32
	}{
		{2, -1, 0},
		{2, math.MaxInt32, math.MaxUint32 - 1},
		{3, math.MaxInt32, math.MaxUint32},
	} {
		pricing := HousePricing{PricePerSquare: tc.sq, PriceAsRent: true}
		bootPrice, bootRent := house.PriceAndRent(tc.tiles, pricing)
		price, rent := ReloadHousePrice(tc.tiles, 37, 83, pricing)
		if bootPrice != tc.want || bootRent != tc.want || price != tc.want || rent != tc.want {
			t.Errorf("tiles=%d perSquare=%d: boot %d/%d reload %d/%d; want %d", tc.tiles, tc.sq, bootPrice, bootRent, price, rent, tc.want)
		}
	}
}
