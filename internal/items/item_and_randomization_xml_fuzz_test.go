// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func FuzzLoadItemsXML(f *testing.F) {
	dir := f.TempDir()
	otb := filepath.Join(dir, "items.otb")
	itemsPath := filepath.Join(dir, "items.xml")
	palettePath := filepath.Join(dir, "randomization.xml")
	if err := os.WriteFile(otb, otbFile(3, ClientVersion860, [][3]uint16{{0, 100, 1}, {0, 101, 2}}), 0o600); err != nil {
		f.Fatal(err)
	}

	f.Add(minimalXML, minimalRand)
	f.Add("", minimalRand)
	f.Add(minimalXML, "<randomization")
	f.Add("<wrong/>", minimalRand)
	f.Add(
		`<items><item fromid="100" toid="101" name="field"><attribute key="field" value="fire"><attribute key="count" value="2"/><attribute key="damage" value="10"/></attribute></item></items>`,
		`<randomization><palette fromid="100" toid="101" randomize="100;101" chance="20"/></randomization>`,
	)

	f.Fuzz(func(t *testing.T, itemXML, paletteXML string) {
		if len(itemXML)+len(paletteXML) > 8<<10 {
			t.Skip()
		}
		for path, source := range map[string]string{itemsPath: itemXML, palettePath: paletteXML} {
			data := []byte(source)
			if !boundedItemXML(path, data) {
				t.Skip()
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}

		catalog, _, err := Load(otb, itemsPath, Options{RandomizationPath: palettePath})
		if err != nil {
			if catalog != nil {
				t.Fatal("failed load returned a catalog")
			}
			return
		}
		if catalog == nil || catalog.Element(100) == nil || catalog.Element(101) == nil {
			t.Fatal("successful load lost an OTB item")
		}
	})
}

func boundedItemXML(path string, data []byte) bool {
	doc, err := tools.ParseXML(path, data)
	if err != nil {
		return true
	}

	// The loader expands ID ranges and field damage schedules into individual entries.
	budget := int64(512)
	for _, node := range doc.Root.Children {
		switch doc.Root.Name {
		case "items":
			if node.Name != "item" {
				continue
			}
			from, hasFrom := readItemXMLString(node, "fromid")
			to, hasTo := readItemXMLString(node, "toid")
			if _, hasID := node.ReadInteger("id"); !hasID && hasFrom && hasTo {
				first := tools.VectorAtoi(tools.ExplodeString(from, ";"))
				last := tools.VectorAtoi(tools.ExplodeString(to, ";"))
				if len(first) == len(last) {
					for i, start := range first {
						budget -= max(0, int64(last[i])-int64(start))
					}
				}
			}
			for _, attr := range node.Children {
				key, _ := readItemXMLString(attr, "key")
				if tools.AsLowerCaseString(key) != "field" {
					continue
				}
				for _, field := range attr.Children {
					key, _ := readItemXMLString(field, "key")
					switch tools.AsLowerCaseString(key) {
					case "count", "start", "damage":
						if v, _ := field.ReadInteger("value"); v < -256 || v > 256 {
							return false
						}
					}
				}
			}
		case "randomization":
			if node.Name != "palette" {
				continue
			}
			from, hasFrom := node.ReadInteger("fromid")
			to, hasTo := node.ReadInteger("toid")
			if _, hasID := node.ReadInteger("itemid"); !hasID && hasFrom && hasTo {
				budget -= max(0, int64(to)-int64(from))
			}
		}
		if budget < 0 {
			return false
		}
	}
	return true
}
