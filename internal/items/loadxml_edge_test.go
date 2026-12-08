// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"errors"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func TestItemsLoadXMLEdges(t *testing.T) {
	for _, tc := range []struct {
		name, file, body string
		line             int
	}{
		{"mismatched_tag", "items.xml", "<items>\n<item></items>", 2},
		{"truncated", "items.xml", "<items>\n<item id=\"100\"", 2},
		{"duplicate_attribute", "items.xml", "<items>\n<item id=\"100\" id=\"101\"/></items>", 2},
		{"unquoted_attribute", "items.xml", "<items>\n<item id=100/></items>", 2},
		{"truncated_randomization", "randomization.xml", "<randomization>\n<config/>", 2},
		{"invalid_range", "items.xml", `<items><item fromid="invalid" toid="100"/><item id="100" name="neighbor"/></items>`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			otb, itemPath := writeItemEdgeFixture(t, dir, minimalXML)
			badPath := writeFile(t, dir, tc.file, []byte(tc.body))
			catalog, warnings, err := Load(otb, itemPath, Options{})
			if tc.line == 0 {
				if err != nil || catalog == nil || catalog.Get(100).Name != "neighbor" {
					t.Fatalf("valid neighbor failed to load: %v", err)
				}
				if len(warnings) != 1 || !strings.Contains(warnings[0].Msg, "Malformed entry") {
					t.Errorf("warnings = %v, want malformed range warning", warnings)
				}
				return
			}
			var xmlErr *tools.XMLError
			if catalog != nil || !errors.As(err, &xmlErr) {
				t.Fatalf("load returned catalog=%t, error=%v (%T), want *tools.XMLError", catalog != nil, err, err)
			}
			if xmlErr.Path != badPath || xmlErr.Line != tc.line || xmlErr.Col < 1 {
				t.Errorf("error location = %q:%d:%d, want %q:%d", xmlErr.Path, xmlErr.Line, xmlErr.Col, badPath, tc.line)
			}
			if len(warnings) != 2 || warnings[1].Msg != xmlErr.Error() {
				t.Errorf("warnings = %v, want XML diagnostic", warnings)
			}
		})
	}
}

func TestItemsLoadXMLIgnoresNonPositiveWorth(t *testing.T) {
	dir := t.TempDir()
	otb := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}, {0, 101, 2}, {0, 102, 3}}))
	xml := writeItemXMLWithDefaults(t, dir, `<items>
		<item id="100"><attribute key="worth" value="0"/></item>
		<item id="101"><attribute key="worth" value="-5"/></item>
		<item id="102"><attribute key="worth" value="1"/></item>
	</items>`)
	catalog, warnings, err := Load(otb, xml, Options{})
	if err != nil {
		t.Fatal(err)
	}

	money := catalog.MoneyMap()
	for _, worth := range []int32{0, -5} {
		if id, ok := money[worth]; ok {
			t.Errorf("MoneyMap[%d] = %d, want no entry", worth, id)
		}
	}
	if id := money[1]; id != 102 {
		t.Errorf("MoneyMap[1] = %d, want 102", id)
	}
	want := []string{
		"[Warning - Items::loadFromXml] Invalid worth 0 for item 100!",
		"[Warning - Items::loadFromXml] Invalid worth -5 for item 101!",
	}
	if len(warnings) != len(want) {
		t.Fatalf("warnings = %v, want one warning for each non-positive worth", warnings)
	}
	for i, msg := range want {
		if warnings[i].Msg != msg {
			t.Errorf("warnings[%d] = %q, want %q", i, warnings[i].Msg, msg)
		}
	}
	if catalog.Get(100).Worth != 0 || catalog.Get(101).Worth != 0 || catalog.Get(102).Worth != 1 {
		t.Errorf("item worth = %d, %d, %d", catalog.Get(100).Worth, catalog.Get(101).Worth, catalog.Get(102).Worth)
	}
}

func writeItemEdgeFixture(t *testing.T, dir, body string) (otbPath, itemPath string) {
	t.Helper()
	otbPath = writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}}))
	return otbPath, writeItemXMLWithDefaults(t, dir, body)
}

func TestItemsLoadXMLSyntaxErrors(t *testing.T) {
	for _, tc := range []struct{ name, body, detail string }{
		{"empty", "", "Document is empty"},
		{"truncated", `<items><item id="100`, "unexpected EOF"},
		{"unclosed_tag", `<items><item id="100">`, "Premature end of data in tag item"},
		{"invalid_attribute", `<items><item id=100/></items>`, "unquoted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			otb, path := writeItemEdgeFixture(t, t.TempDir(), tc.body)

			catalog, warnings, err := Load(otb, path, Options{})
			var xmlErr *tools.XMLError
			if catalog != nil || !errors.As(err, &xmlErr) {
				t.Fatalf("catalog=%t, error=%v (%T), want *tools.XMLError", catalog != nil, err, err)
			}
			if xmlErr.Path != path || xmlErr.Line != 1 || xmlErr.Col < 1 || !strings.Contains(xmlErr.Msg, tc.detail) {
				t.Errorf("XML diagnostic = %v, want %q at %s:1", xmlErr, tc.detail, path)
			}
			if len(warnings) != 2 || warnings[1].Msg != xmlErr.Error() {
				t.Errorf("warnings = %v, want loader warning and XML diagnostic", warnings)
			}
		})
	}
}

func TestItemsLoadXMLValueRanges(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"non_numeric", "invalid"},
		{"outside_int32", "4294967296"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<items><item id="100" name="neighbor"/><item fromid="` + tc.value + `" toid="` + tc.value + `" name="bad"/></items>`
			otb, path := writeItemEdgeFixture(t, t.TempDir(), body)

			catalog, warnings, err := Load(otb, path, Options{})
			if err != nil || catalog == nil || catalog.Get(100).Name != "neighbor" {
				t.Fatalf("valid item was not preserved: %v", err)
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0].Msg, "Malformed entry") {
				t.Errorf("warnings = %v, want malformed range warning", warnings)
			}
		})
	}
}
