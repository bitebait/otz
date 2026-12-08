// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
)

func FuzzMonstersXML(f *testing.F) {
	dir := f.TempDir()
	otbPath := filepath.Join(dir, "items.otb")
	xmlPath := filepath.Join(dir, "items.xml")
	randPath := filepath.Join(dir, "randomization.xml")
	// The OTB version header and empty root initialize the catalog fallback item.
	otb := append([]byte{0, 0, 0, 0, 0xfe, 0, 0, 0, 0, 0, 1, 140, 0, 3, 0, 0, 0, byte(items.ClientVersion860), 0, 0, 0, 0, 0, 0, 0}, make([]byte, 128)...)
	for path, data := range map[string][]byte{
		otbPath: append(otb, 0xff), xmlPath: []byte("<items/>"), randPath: []byte("<randomization/>"),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			f.Fatal(err)
		}
	}
	catalog, _, err := items.Load(otbPath, xmlPath, items.Options{RandomizationPath: randPath})
	if err != nil {
		f.Fatal(err)
	}

	const index = `<monsters><monster file="entry.xml" name="Rat"/></monsters>`
	fuzzDatapackXML(f, "monsters", []fuzzXMLSeed{
		{index, `<monster name="Rat"><health now="20" max="20"/><loot><item id="100-102" chance="900"/></loot></monster>`},
		{index, "<monster"},
	}, func(t *testing.T, _, path string, read datapack.XMLLoader) bool {
		result, _, err := datapack.LoadMonstersWith(path, catalog, datapack.MonsterOptions{ReadXML: read})
		if (result != nil) != (err == nil) {
			t.Fatalf("inconsistent monster catalog and error: %v", err)
		}
		return err == nil
	})
}
