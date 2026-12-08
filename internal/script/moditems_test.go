// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/tools"
)

func FuzzPreflightModItemsXML(f *testing.F) {
	const enabled = `<mod name="on" enabled="yes">
		<item id="100" name="changed"><attribute key="weight" value="123"/></item>
		<item id="100" article="an"/>
		<item id="999" name="missing"/>
		<item id="-1" name="out of range"/>
		<item name="missing id"/>
	</mod>`
	f.Add(enabled)
	f.Add(`<mod name="off" enabled="no"><item id="100" name="disabled"/></mod>`)
	f.Add(`<mod enabled="yes"><item id="100" name="unnamed"/></mod>`)
	f.Add(`<mod name="broken" enabled="yes"><item id="100" name="broken"/>`)
	f.Add(`<mods name="wrong root" enabled="yes"><item id="100" name="wrong"/></mods>`)
	base := modItemCatalog(f)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		dir := t.TempDir() + "/"
		writeFile(t, dir+"fuzz.xml", source)
		cat := base.Clone()
		previous, sentinel := cat.Element(100), cat.Element(101)
		if err := ApplyModItems(dir, cat); err != nil {
			t.Fatal(err)
		}
		if previous.Name != "original" || sentinel.Name != "sentinel" {
			t.Fatal("preflight mutated a published item")
		}
		doc, err := tools.ParseXML("fuzz.xml", []byte(source))
		canChange := false
		if err == nil && doc.Root.Name == "mod" {
			_, named := doc.Root.ReadString("name")
			mode, _ := doc.Root.ReadString("enabled")
			canChange = named && tools.BooleanString(mode)
		}
		if !canChange && (cat.Element(100) != previous || cat.Element(101) != sentinel) {
			t.Fatal("an ineligible mod changed the catalog")
		}
		if source == enabled {
			runtime := base.Clone()
			d := fuzzDeps(t)
			d.ModsDir = dir
			m := NewScriptManager(d)
			defer closeModVMs(m)
			m.Handlers.Item = func(n *tools.XMLNode, id int32) { runtime.ParseModItem(n, uint32(id)) }
			if !m.LoadMods() {
				t.Fatal("cannot load the fixture mod at runtime")
			}
			checkModStacks(t, m)
			got, want := cat.Element(100), runtime.Element(100)
			if got.Name != "changed" || got.Article != "an" || got.Weight != 1.23 ||
				got.Name != want.Name || got.Article != want.Article || got.Weight != want.Weight ||
				cat.Element(999) != nil || cat.Element(^uint32(0)) != nil || cat.Element(101) != sentinel {
				t.Fatalf("preflight item fields differ from runtime: %q/%q/%g vs %q/%q/%g",
					got.Name, got.Article, got.Weight, want.Name, want.Article, want.Weight)
			}
		}
	})
}

func modItemCatalog(t testing.TB) *items.Catalog {
	t.Helper()
	dir := t.TempDir()
	b := []byte{0, 0, 0, 0, otb.NodeStart, 0, 0, 0, 0, 0, 1, 140, 0}
	b = append(b, 3, 0, 0, 0, byte(items.ClientVersion860), 0, 0, 0, 1, 0, 0, 0)
	b = append(b, make([]byte, 128)...)
	for _, id := range []byte{100, 101} {
		b = append(b, otb.NodeStart, 0, 0, 0, 0, 0, 0x10, 2, 0, id, 0, 0x11, 2, 0, id, 0, otb.NodeEnd)
	}
	b = append(b, otb.NodeEnd)
	otbPath, xmlPath := filepath.Join(dir, "items.otb"), filepath.Join(dir, "items.xml")
	writeFile(t, otbPath, string(b))
	writeFile(t, xmlPath, `<items><item id="100" name="original"/><item id="101" name="sentinel"/></items>`)
	writeFile(t, filepath.Join(dir, "randomization.xml"), `<randomization/>`)
	cat, _, err := items.Load(otbPath, xmlPath, items.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}
