// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func utoa(v uint32) string { return strconv.FormatUint(uint64(v), 10) }

func modItemNode(t *testing.T, xml string) (*tools.XMLNode, uint32) {
	t.Helper()
	doc, err := tools.ParseXML("mod.xml", []byte("<mod>"+xml+"</mod>"))
	if err != nil {
		t.Fatal(err)
	}
	n := doc.Root.Children[0]
	id, ok := n.ReadInteger("id")
	if !ok {
		t.Fatalf("node without an ID: %s", xml)
	}
	return n, uint32(id)
}

func warnTexts(ws []Warning) string {
	var b []string
	for _, w := range ws {
		b = append(b, w.Msg)
	}
	return strings.Join(b, "|")
}

func TestParseModItemHighscoreBook(t *testing.T) {
	c, _ := loadReal(t)
	doc, err := tools.ParseXMLFile("../../reference/3777/mods/highscorebook.xml")
	if err != nil {
		t.Fatal(err)
	}
	var node *tools.XMLNode
	for _, ch := range doc.Root.Children {
		if ch.Name == "item" {
			node = ch
		}
	}
	if node == nil {
		t.Fatal("highscorebook.xml is missing <item>")
	}
	before := c.Get(1981)
	if before.Name != "fat green book" || before.Weight != 13 {
		t.Fatalf("items.xml:1383 changed: %q weight %v", before.Name, before.Weight)
	}
	other := *c.Get(1982)
	count, size := c.Count(), c.Size()

	if ws := c.ParseModItem(node, 1981); len(ws) != 0 {
		t.Fatalf("override=\"yes\" should not warn: %v", ws)
	}
	it := c.Get(1981)

	if it == before || before.Name != "fat green book" || before.Article != "a" {
		t.Errorf("published type was mutated or not replaced: old name %q, same address %v", before.Name, it == before)
	}

	if it.Name != "highscore book" || it.Article != "a" || it.Weight != 13 || it.PluralName != "fat green books" {
		t.Errorf("1981 = %q article %q weight %v plural %q", it.Name, it.Article, it.Weight, it.PluralName)
	}
	if id := c.IDByName("HighScore Book"); id != 1981 {
		t.Errorf("IDByName = %d", id)
	}

	if id := c.IDByName("fat green book"); id != 1966 {
		t.Errorf("IDByName(fat green book) = %d, want 1966", id)
	}
	if got := *c.Get(1982); !reflect.DeepEqual(got, other) {
		t.Error("The node modified a different item")
	}
	if c.Count() != count || c.Size() != size {
		t.Errorf("count changed: %d/%d → %d/%d", count, size, c.Count(), c.Size())
	}

	for i := uint32(100); c.Element(i) != nil; i++ {
		e := c.Element(i)
		if e.Name == "" {
			continue
		}
		want := int32(-1)
		for j := uint32(100); c.Element(j) != nil; j++ {
			if strings.EqualFold(c.Element(j).Name, e.Name) {
				want = int32(j)
				break
			}
		}
		if got := c.IDByName(e.Name); got != want {
			t.Fatalf("IDByName(%q) = %d, scan found %d", e.Name, got, want)
		}
	}
}

func TestParseModItemDuplicateWarning(t *testing.T) {
	c, _ := loadReal(t)
	for _, tc := range []struct{ attrs, want string }{
		{``, "[Warning - Items::loadFromXml] Duplicate registered item with id 1981"},
		{` override="no"`, "[Warning - Items::loadFromXml] Duplicate registered item with id 1981"},
		{` override="false"`, "[Warning - Items::loadFromXml] Duplicate registered item with id 1981"},
		{` override="yes"`, ""},
		{` override="1"`, ""},
		{` override="true"`, ""},
	} {
		n, id := modItemNode(t, `<item id="1981" name="x"`+tc.attrs+`/>`)
		if got := warnTexts(c.ParseModItem(n, id)); got != tc.want {
			t.Errorf("override%q: warnings %q, want %q", tc.attrs, got, tc.want)
		}
	}
}

func TestParseModItemRecreatesLowIDs(t *testing.T) {
	c, _ := loadReal(t)
	old := c.Element(5)
	if old == nil || old.Name == "" {
		t.Skip("item ID 5 is missing from the catalog")
	}
	n, id := modItemNode(t, `<item id="20005" name="mod five" article="a"><attribute key="weight" value="250"/></item>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 {
		t.Fatalf("warnings %v", ws)
	}
	it := c.Element(5)
	if it == old || it.ID != 5 || it.Name != "mod five" || it.Article != "a" || it.Weight != 2.5 {
		t.Errorf("type 5 = %+v", it)
	}
	if c.IDByName("mod five") != -1 {
		t.Errorf("IDByName = %d", c.IDByName("mod five"))
	}
	if ws := c.ParseModItem(n, id); len(ws) != 0 || c.Element(5) != it {
		t.Errorf("Reapplying an identical node should preserve the type and produce no warning: %v", ws)
	}

	for _, bad := range []string{"20000", "20100"} {
		n, id := modItemNode(t, `<item id="`+bad+`" name="x" override="yes"/>`)
		c.ParseModItem(n, id)
	}
}

func TestParseModItemUnknownID(t *testing.T) {
	c, _ := loadReal(t)
	count := c.Count()
	n, id := modItemNode(t, `<item id="50000" name="ghost" override="yes"/>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 {
		t.Fatalf("warnings %v", ws)
	}
	n, id = modItemNode(t, `<item id="50001" name="ghost2"/>`)
	if got := warnTexts(c.ParseModItem(n, id)); got != "[Warning - Items::loadFromXml] Duplicate registered item with id 50001" {
		t.Errorf("warnings %q", got)
	}
	if c.Count() != count || c.Element(50000) != nil || c.Get(50000).Name != "" || c.IDByName("ghost") != -1 {
		t.Error("Catalog accepted an unknown ID")
	}
}

func TestParseModItemWorth(t *testing.T) {
	c, _ := loadReal(t)
	state := c.cur.Load()
	n, id := modItemNode(t, `<item id="1981" override="yes"><attribute key="worth" value="123456"/></item>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 {
		t.Fatalf("warnings %v", ws)
	}
	if _, ok := state.money[123456]; ok || state.types[1981].Worth != 0 {
		t.Error("The previously published money map or type was mutated")
	}
	if c.MoneyMap()[123456] != 1981 || c.Get(1981).Worth != 123456 {
		t.Errorf("money %v worth %d", c.MoneyMap()[123456], c.Get(1981).Worth)
	}
	n, id = modItemNode(t, `<item id="1982"><attribute key="worth" value="123456"/></item>`)
	got := warnTexts(c.ParseModItem(n, id))
	if !strings.Contains(got, "Duplicated money item 1982 with worth 123456!") || c.MoneyMap()[123456] != 1981 {
		t.Errorf("duplicate: %q, map %v", got, c.MoneyMap()[123456])
	}
}

func TestParseModItemReapplyDoesNotWrite(t *testing.T) {
	c, _ := loadReal(t)
	n, id := modItemNode(t, `<item id="1981" article="a" name="highscore book" override="yes"/>`)
	c.ParseModItem(n, id)
	it, state := c.Get(1981), c.cur.Load()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if c.Get(1981).Name != "highscore book" || c.IDByName("highscore book") != 1981 {
						t.Error("inconsistent read")
						return
					}
					_ = c.MoneyMap()
				}
			}
		}()
	}
	for i := 0; i < 300; i++ {
		if ws := c.ParseModItem(n, id); len(ws) != 0 {
			t.Errorf("warnings %v", ws)
			break
		}
	}
	close(stop)
	wg.Wait()
	if c.cur.Load() != state || c.Get(1981) != it {
		t.Error("Reapplying the same node published a new state")
	}

	n2, id2 := modItemNode(t, `<item id="1981" name="renamed book" override="yes"/>`)
	c.ParseModItem(n2, id2)
	if c.cur.Load() == state || c.Get(1981) == it || c.Get(1981).Name != "renamed book" ||
		c.IDByName("renamed book") != 1981 || c.IDByName("highscore book") != -1 {
		t.Errorf("name %q, lookup by name %d/%d", c.Get(1981).Name, c.IDByName("renamed book"), c.IDByName("highscore book"))
	}
	if it.Name != "highscore book" || state.byName["highscore book"] != 1981 || state.byName["renamed book"] != 0 {
		t.Error("The previously published type or map was mutated")
	}
}

func TestLoadKeepsScratch(t *testing.T) {
	c, _ := loadReal(t)
	if c.scratch == nil {
		t.Fatal("Catalog.scratch is empty")
	}
}

func firstFree(t *testing.T, c *Catalog, not ...uint16) uint16 {
	t.Helper()
	for i := uint32(100); c.Element(i) != nil; i++ {
		e := c.Element(i)
		skip := false
		for _, n := range not {
			skip = skip || e.ID == n
		}
		if !skip && e.TransformToFree == 0 {
			return e.ID
		}
	}
	t.Fatal("no type with TransformToFree 0")
	return 0
}

func TestParseModItemReciprocalIsPublishedNotWritten(t *testing.T) {
	c, _ := loadReal(t)

	c.Get(1762).TransformToFree = 0
	main0, dest0, state0 := c.Get(1754), c.Get(1762), c.cur.Load()
	n, id := modItemNode(t, `<item id="1754" override="yes"><attribute key="maleTransformTo" value="1762"/></item>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 {
		t.Fatalf("warnings %v", ws)
	}
	if dest0.TransformToFree != 0 {
		t.Errorf("published target was mutated: TransformToFree = %d", dest0.TransformToFree)
	}
	if got := c.Get(1762); got == dest0 || got.TransformToFree != 1754 {
		t.Errorf("new target: same address %v, TransformToFree = %d, want 1754", got == dest0, got.TransformToFree)
	}
	if c.Get(1754) != main0 {
		t.Error("The main item is unchanged and should retain its published pointer")
	}
	if state0.types[1762] != dest0 || state0.types[1754] != main0 || state0.byName["bed"] == 0 {
		t.Error("Previously published list or indexes were mutated")
	}
	if c.cur.Load() == state0 {
		t.Error("Target change was not published")
	}

	state1 := c.cur.Load()
	c.ParseModItem(n, id)
	if c.cur.Load() != state1 {
		t.Error("Reapplying the same node published another state")
	}
}

func TestParseModItemRaceWithCatalogReader(t *testing.T) {
	c, _ := loadReal(t)
	target := firstFree(t, c, 1754, 1981)
	nodeA, idA := modItemNode(t, `<item id="1754" override="yes" name="alpha bed"><attribute key="maleTransformTo" value="`+utoa(uint32(target))+`"/></item>`)
	nodeB, idB := modItemNode(t, `<item id="1754" override="yes" name="beta bed"><attribute key="maleTransformTo" value="1762"/></item>`)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = c.Get(1754).Name
				_ = c.Get(1754).TransformUseTo[SexMale]
				_ = c.Get(int32(target)).TransformToFree
				_ = c.Get(1762).TransformToFree
				_ = c.IDByName("alpha bed")
				_ = c.IDByName("fat green book")
				_ = c.ByClientID(100)
				_ = c.Count() + c.Size()
				_ = c.MoneyMap()
				n := 0
				c.ForEach(func(*ItemType) { n++ })
			}
		}()
	}
	for i := 0; i < 200; i++ {
		c.ParseModItem(nodeA, idA)
		c.ParseModItem(nodeB, idB)
	}
	close(stop)
	wg.Wait()
	if got := c.Get(int32(target)).TransformToFree; got != 1754 {
		t.Errorf("target %d: TransformToFree = %d, want 1754", target, got)
	}
}
