// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func inspectFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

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
	for _, tc := range []struct {
		name, otbFixture string
		offset           int64
	}{
		{name: "missing OTB", offset: -1},
		{name: "truncated OTB", otbFixture: "truncated.otb.hex", offset: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			otbPath := filepath.Join(dir, "items.otb")
			if tc.otbFixture != "" {
				otbBytes, err := hex.DecodeString(string(bytes.TrimSpace(inspectFixture(t, tc.otbFixture))))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, dir, "items.otb", otbBytes)
			}
			itemsXML := inspectFixture(t, "malformed-items.xml")
			itemsXML = bytes.ReplaceAll(itemsXML, []byte("\r\n"), []byte("\n"))
			itemsPath := writeFile(t, dir, "items.xml", bytes.ReplaceAll(itemsXML, []byte("\n"), []byte("\r\n")))
			palettePath := writeFile(t, dir, "palette.xml", inspectFixture(t, "wrong-palette.xml"))
			result := Inspect(otbPath, itemsPath, Options{RandomizationPath: palettePath})
			if result.Catalog != nil || result.OTBOnly || len(result.Findings) != 4 {
				t.Fatalf("invalid resources: %+v", result)
			}
			otb := inspectFinding(t, result, "items.otb")
			if !otb.Fatal || otb.Path != otbPath || otb.Offset != tc.offset || otb.Line != 0 {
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
		})
	}
}

func TestInspectChecksReadableXMLWithoutOTB(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "randomization.xml", inspectFixture(t, "default-randomization.xml"))
	itemsPath := writeFile(t, dir, "items.xml", inspectFixture(t, "missing-item-id.xml"))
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
	itemsPath := writeFile(t, dir, "items.xml", inspectFixture(t, "minimal-items.xml"))
	palettePath := writeFile(t, dir, "randomization.xml", inspectFixture(t, "malformed-randomization.xml"))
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
	itemsPath := writeFile(t, dir, "items.xml", inspectFixture(t, "item-ranges.xml"))
	palettePath := writeFile(t, dir, "randomization.xml", inspectFixture(t, "randomization-range.xml"))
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
