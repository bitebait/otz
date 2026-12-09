// SPDX-License-Identifier: GPL-3.0-or-later

package items

import "testing"

func TestItemXMLPickupableAndTextMetadata(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "randomization.xml", []byte(minimalRand))
	otbPath := writeFile(t, dir, "items.otb", otbFile(3, ClientVersion860, [][3]uint16{
		{0, 100, 1}, {0, 101, 2}, {0, 102, 3}, {0, 103, 4},
	}))
	xmlPath := writeFile(t, dir, "items.xml", []byte(`<items>
		<item id="100">
			<attribute key="pickupable" value="-1"/>
			<attribute key="text" value="Caf&#233; &amp; tea"/>
			<attribute key="writer" value="Author"/>
			<attribute key="date" value="1228161600"/>
		</item>
		<item id="101">
			<attribute key="pickupable" value="1"/>
			<attribute key="pickupable" value="0"/>
			<attribute key="allowpickupable" value="1"/>
			<attribute key="text" value="Previous text"/>
			<attribute key="text" value=""/>
			<attribute key="date" value="-1"/>
			<attribute key="date"/>
		</item>
		<item id="102"/>
		<item id="103">
			<attribute key="date" value="2147483648"/>
		</item>
	</items>`))
	cat, warnings, err := Load(otbPath, xmlPath, Options{})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("load failed: error=%v, warnings=%v", err, warnings)
	}

	cases := []struct {
		name            string
		id              int32
		pickupable      bool
		allowPickupable bool
		text            string
		writer          string
		date            uint32
	}{
		{name: "text and writer", id: 100, pickupable: true, text: "Caf\xe9 & tea", writer: "Author", date: 1228161600},
		{name: "overrides and negative date", id: 101, allowPickupable: true, date: 4294967295},
		{name: "omitted attributes", id: 102},
		{name: "date above signed range", id: 103, date: 2147483648},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := cat.Get(tc.id)
			eq(t, "pickupable", it.Pickupable, tc.pickupable)
			eq(t, "allowpickupable", it.AllowPickupable, tc.allowPickupable)
			eq(t, "text", it.Text, tc.text)
			eq(t, "writer", it.Writer, tc.writer)
			eq(t, "date", it.Date, tc.date)
		})
	}
}
