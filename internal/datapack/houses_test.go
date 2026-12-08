// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func FuzzHousesXML(f *testing.F) {
	f.Add(uint16(1), uint16(200), false, false, "DAILY")
	f.Add(uint16(2), uint16(0), true, true, "Weekly")
	f.Add(uint16(7), uint16(80), true, false, "never")
	f.Fuzz(func(t *testing.T, rawID, rent uint16, duplicate, missing bool, rentToken string) {
		if len(rentToken) > 128 {
			t.Skip()
		}
		periods := map[string]RentPeriod{"daily": RentPeriodDaily, "weekly": RentPeriodWeekly, "monthly": RentPeriodMonthly, "yearly": RentPeriodYearly}
		wantPeriod, known := periods[tools.AsLowerCaseString(rentToken)]
		if !known {
			wantPeriod = RentPeriodNever
		}
		if ParseRentPeriod(rentToken) != wantPeriod {
			t.Fatalf("unexpected rent period for %q", rentToken)
		}
		id := uint32(rawID) + 1
		source := fmt.Sprintf("<houses>\n<house houseid=\"%d\" name=\"First\" townid=\"2\" rent=\"%d\" entryx=\"42\" entryy=\"41\"/>\n", id, rent)
		wantCount, wantRent := 1, uint32(rent)
		if duplicate {
			source += fmt.Sprintf("<house houseid=\"%d\" rent=\"7\"/>\n", id)
			wantCount, wantRent = 2, 7
		}
		if missing {
			source += "<house name=\"missing id\"/>\n<house houseid=\"0\"/>\n"
		}
		path := filepath.Join(t.TempDir(), "houses.xml")
		fuzzDatapackWrite(t, path, source+"</houses>")
		nodes, _, err := LoadHouseNodes(path)
		catalog, _, mergedErr := LoadHouses(path)
		if missing {
			for _, e := range []error{err, mergedErr} {
				var d *XMLContentError
				if !errors.As(e, &d) || d.Path != path || d.Line != wantCount+2 {
					t.Fatalf("unexpected content diagnostic: %v", e)
				}
			}
		} else if err != nil || mergedErr != nil {
			t.Fatalf("unexpected house errors: %v, %v", err, mergedErr)
		}
		if len(nodes) != wantCount || nodes[0].ID != id || !nodes[0].HasName || !nodes[0].HasTown ||
			!nodes[0].HasEntryX || !nodes[0].HasEntryY || nodes[0].HasEntryZ || !nodes[0].HasRent {
			t.Fatalf("wrong ordered house nodes: %+v", nodes)
		}
		if duplicate && (nodes[1].ID != id || nodes[1].HasName || nodes[1].HasEntryX || !nodes[1].HasRent) {
			t.Fatalf("wrong duplicate node: %+v", nodes[1])
		}
		house, ok := catalog.ByID(id)
		if !ok || len(catalog.List) != 1 || house.Name != "First" || house.TownID != 2 || house.Rent != wantRent {
			t.Fatalf("wrong consolidated house: %+v", house)
		}
	})
}
