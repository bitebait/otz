// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
)

func FuzzNPCXML(f *testing.F) {
	fuzzDatapackXML(f, "npc", []fuzzXMLSeed{
		{main: `<npc name="Demo"><health now="50" max="80"/><interaction><interact keywords="hi"><response text="Hello"/></interact></interaction></npc>`},
		{main: `<npc name="Demo"><look type="invalid"/></npc>`},
	}, func(t *testing.T, dir, path string, read datapack.XMLLoader) bool {
		result, _, err := datapack.LoadNpc(path, datapack.NpcOptions{DataDir: dir, ModsDir: dir, ReadXML: read})
		if (result != nil) != (err == nil) {
			t.Fatalf("inconsistent NPC and error: %v", err)
		}
		return err == nil
	})
}
