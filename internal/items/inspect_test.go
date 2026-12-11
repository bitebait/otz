// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func inspectFinding(t *testing.T, result Inspection, code string) Finding {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.Code == code {
			return finding
		}
	}
	t.Fatalf("missing finding %s in %+v", code, result.Findings)
	return Finding{}
}

func TestInspectIndependentItemResources(t *testing.T) {
	for _, broken := range []bool{false, true} {
		dir := t.TempDir()
		otbPath := filepath.Join(dir, "items.otb")
		if broken {
			writeFile(t, dir, "items.otb", []byte{0, 0, 0, 0, 0xfe})
		}
		itemsPath := writeFile(t, dir, "items.xml", []byte("<items>\r\n<item></items>"))
		palettePath := writeFile(t, dir, "palette.xml", []byte("\n<wrong/>"))
		result := Inspect(otbPath, itemsPath, Options{RandomizationPath: palettePath})
		if result.Catalog != nil || result.OTBOnly || len(result.Findings) != 4 {
			t.Fatalf("invalid resources: %+v", result)
		}
		otb := inspectFinding(t, result, "items.otb")
		if !otb.Fatal || otb.Path != otbPath || (otb.Offset >= 0) != broken || otb.Line != 0 {
			t.Errorf("OTB finding: %+v", otb)
		}
		unavailable := inspectFinding(t, result, "items.catalog_unavailable")
		if unavailable.Fatal || unavailable.Path != otbPath || unavailable.Offset != -1 {
			t.Errorf("catalog finding: %+v", unavailable)
		}
		for _, want := range []struct{ code, path string }{{"items.xml", itemsPath}, {"items.randomization", palettePath}} {
			finding := inspectFinding(t, result, want.code)
			if !finding.Fatal || finding.Path != want.path || finding.Line != 2 || finding.Offset != -1 {
				t.Errorf("XML finding: %+v", finding)
			}
		}
	}
}

func TestInspectChecksReadableXMLWithoutOTB(t *testing.T) {
	dir := t.TempDir()
	itemsPath := writeItemXMLWithDefaults(t, dir, "<items>\n<item id=\"100\"/><item name=\"no id\"/>\n</items>")
	result := Inspect(filepath.Join(dir, "missing.otb"), itemsPath, Options{})
	if result.Catalog != nil || result.OTBOnly || len(result.Findings) != 3 {
		t.Fatalf("missing catalog: %+v", result)
	}
	finding := inspectFinding(t, result, "items.xml_warning")
	if finding.Fatal || finding.Line != 2 || finding.Path != itemsPath {
		t.Errorf("item selector finding: %+v", finding)
	}
}

func TestInspectReturnsIndexedOTBWithoutPartialXML(t *testing.T) {
	dir := t.TempDir()
	otbPath := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 5000}}))
	itemsPath := writeFile(t, dir, "items.xml", []byte(minimalXML))
	palettePath := writeFile(t, dir, "randomization.xml", []byte("<randomization>\n<palette>\n</randomization>"))
	result := Inspect(otbPath, itemsPath, Options{})
	if result.Catalog == nil || !result.OTBOnly || len(result.Findings) != 2 {
		t.Fatalf("OTB-only result: %+v", result)
	}
	if it := result.Catalog.ByClientID(5000); it == nil || it.ID != 100 || it.Name != "" {
		t.Errorf("OTB-only item: %+v", it)
	}
	finding := inspectFinding(t, result, "items.randomization")
	if finding.Fatal || finding.Path != palettePath || finding.Line != 3 {
		t.Errorf("recovery cause: %+v", finding)
	}
	if finding := inspectFinding(t, result, "items.otb_only"); finding.Fatal {
		t.Errorf("recovery finding: %+v", finding)
	}
}

func TestInspectItemRangeWarningsPreserveCatalog(t *testing.T) {
	dir := t.TempDir()
	otbPath := writeFile(t, dir, "items.otb", otbFile(3, 19, [][3]uint16{{0, 100, 5000}, {0, 102, 5002}}))
	itemsPath := writeFile(t, dir, "items.xml", []byte(`<items>
<item id="20001" name="low"/>
<item fromid="100;102" toid="101;103" name="range"/>
</items>`))
	palettePath := writeFile(t, dir, "randomization.xml", []byte(`<randomization>
<palette itemid="100" randomize="102;103"/>
</randomization>`))
	opt := Options{SkipItemsVersion: true}
	result := Inspect(otbPath, itemsPath, opt)
	if result.Catalog == nil || result.OTBOnly || len(result.Findings) != 3 {
		t.Fatalf("range result: %+v", result)
	}
	var idNames []string
	for _, id := range []int32{1, 100, 101, 102} {
		idNames = append(idNames, result.Catalog.Get(id).Name)
	}
	if !slices.Equal(idNames, []string{"low", "range", "range", "range"}) || result.Catalog.Version().Minor != 19 {
		t.Errorf("indexed catalog: names %q, version %+v", idNames, result.Catalog.Version())
	}
	for _, want := range []struct {
		code, path string
		line       int
	}{{"items.xml_id", itemsPath, 3}, {"items.randomization_choice", palettePath, 2}} {
		finding := inspectFinding(t, result, want.code)
		if finding.Fatal || finding.Path != want.path || finding.Line != want.line || !strings.Contains(finding.Detail, "ID 103") {
			t.Errorf("range finding: %+v", finding)
		}
	}
	if finding := inspectFinding(t, result, "items.otb_version_ignored"); finding.Fatal || finding.Path != otbPath {
		t.Errorf("accepted version finding: %+v", finding)
	}
}
