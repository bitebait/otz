// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func FuzzNPCInteractionIncludesXML(f *testing.F) {
	f.Add(uint16(1), false, false, false)
	f.Add(uint16(0), true, true, true)
	f.Add(uint16(45), true, false, true)
	f.Fuzz(func(t *testing.T, reply uint16, cycle, missing, duplicate bool) {
		dir := t.TempDir()
		path := filepath.Join(dir, "npc", "test.xml")
		lib := filepath.Join(dir, "npc", "lib")
		cycleInclude, missingInclude, duplicateInclude := "", "", ""
		if cycle {
			cycleInclude = `<include file="./shared.xml"/>`
		}
		if missing {
			missingInclude = `<include file="missing.xml"/>`
		}
		if duplicate {
			duplicateInclude = `<include file="shared.xml"/>`
		}
		sharedText := fmt.Sprintf("included-%d", reply)
		fuzzDatapackWrite(t, filepath.Join(lib, "shared.xml"), fmt.Sprintf(`<interaction>
<interact keywords="middle"><response text="%s"/></interact><include file="nested.xml"/></interaction>`, sharedText))
		fuzzDatapackWrite(t, filepath.Join(lib, "nested.xml"), `<interaction>`+cycleInclude+
			`<interact keywords="nested"><response text="nested"/></interact></interaction>`)
		fuzzDatapackWrite(t, path, `<npc name="Fixture"><interaction>
<interact keywords="start"><response text="before"/></interact><include file="shared.xml"/>`+missingInclude+duplicateInclude+
			`<interact keywords="end"><response text="after"/></interact></interaction></npc>`)
		npc, warnings, err := LoadNpc(path, NpcOptions{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"before", sharedText, "nested"}
		if duplicate {
			want = append(want, sharedText, "nested")
		}
		want = append(want, "after")
		var got []string
		for _, response := range npc.Responses() {
			rel, err := filepath.Rel(dir, response.XMLFile)
			if response.Line < 1 || err != nil || !filepath.IsLocal(rel) {
				t.Fatalf("incorrect response source: %+v", response)
			}
			got = append(got, response.Output)
		}
		var cycles, missingFiles int
		for _, warning := range warnings {
			cycles += fuzzBoolCount(strings.Contains(warning.Msg, "Cyclic interaction include"))
			missingFiles += fuzzBoolCount(strings.Contains(warning.Msg, "Cannot load interaction file (missing.xml)"))
		}
		if !slices.Equal(got, want) || cycles != fuzzBoolCount(cycle)*(1+fuzzBoolCount(duplicate)) || missingFiles != fuzzBoolCount(missing) {
			t.Fatalf("wrong include ordering or diagnostics: %v, %v", got, warnings)
		}
	})
}
