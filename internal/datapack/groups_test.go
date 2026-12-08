// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"testing"
)

func FuzzGroupsXML(f *testing.F) {
	f.Add(int64(0), uint16(0), int32(0), false)
	f.Add(int64(-1), uint16(4), int32(-1), true)
	f.Fuzz(func(t *testing.T, flags int64, access uint16, limit int32, duplicate bool) {
		source := fmt.Sprintf(`<groups><group name="missing"/><group id="4" name="Original" flags="%d" access="%d" depotLimit="%d"/>`, flags, access, limit)
		wantName := "Original"
		if duplicate {
			source += fmt.Sprintf(`<group id="4" name="Duplicate" flags="%d" access="%d" depotLimit="%d"/>`, flags, access, limit)
			wantName = "Duplicate"
		}
		old, warnings, err := fuzzChannelsXMLLoader(source + "</groups>").LoadGroups("groups.xml")
		if err != nil || old.Len() != 1 || len(warnings) != 1 {
			t.Fatalf("wrong groups or warnings: %v, %v", warnings, err)
		}
		group, ok := old.Lookup(4)
		if !ok || group.FullName != wantName || group.Flags != uint64(flags) || group.GhostAccess != access ||
			group.DepotLimitValue != uint32(max(0, limit)) || old.IDByName(wantName) != 4 {
			t.Fatalf("wrong group: %+v", group)
		}
		next, _ := old.WithModGroup(fuzzDatapackNode(t, `<group id="4" name="Changed"/>`))
		if next.Get(4).FullName != "Changed" || old.Get(4) != group || group.FullName != wantName {
			t.Fatal("mod did not preserve the earlier group")
		}
	})
}
