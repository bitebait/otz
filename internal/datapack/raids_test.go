// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
)

func FuzzRaidsXML(f *testing.F) {
	const index = `<raids><raid file="entry.xml" name="Demo" interval2="5"/></raids>`
	fuzzDatapackXML(f, "raids", []fuzzXMLSeed{
		{index, `<raid><announce delay="1000" message="Demo"/></raid>`},
		{index, "<raid"},
	}, func(t *testing.T, _, path string, read datapack.XMLLoader) bool {
		result, _, err := datapack.LoadRaidsWith(path, datapack.RaidOptions{
			ReadXML:         read,
			ConfigureScript: func(datapack.RaidScriptSource) (bool, []datapack.Warning) { return false, nil },
		})
		if (result != nil) != (err == nil) {
			t.Fatalf("inconsistent raid catalog and error: %v", err)
		}
		return err == nil
	})
}
