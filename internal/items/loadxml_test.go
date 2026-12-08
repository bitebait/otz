// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func FuzzItemsXML(f *testing.F) {
	for _, seed := range []string{
		minimalXML,
		"",
		"<items><item",
		"<items><item name=\"\xff\"/></items>",
		`<items><item id="x" name="invalid"/></items>`,
		`<items><item fromid="100" toid="103"><attribute key="field" value="fire"><attribute key="count" value="3"/><attribute key="damage" value="5"/></attribute></item></items>`,
	} {
		f.Add(seed)
	}

	dir := f.TempDir()
	otbPath := filepath.Join(dir, "items.otb")
	xmlPath := filepath.Join(dir, "items.xml")
	randPath := filepath.Join(dir, "randomization.xml")
	for path, data := range map[string][]byte{
		otbPath:  otbFile(3, ClientVersion860, [][3]uint16{{0, 100, 1}}),
		randPath: []byte(minimalRand),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			f.Fatal(err)
		}
	}

	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 8<<10 {
			t.Skip()
		}
		data := []byte(body)
		if !boundedItemXML(xmlPath, data) {
			t.Skip()
		}
		if err := os.WriteFile(xmlPath, data, 0o600); err != nil {
			t.Fatal(err)
		}
		doc, parseErr := tools.ParseXML(xmlPath, data)
		wantLoaded := parseErr == nil && doc.Root.Name == "items"
		cat, _, err := Load(otbPath, xmlPath, Options{RandomizationPath: randPath})
		if (err == nil) != wantLoaded || (cat != nil) != wantLoaded {
			t.Fatalf("Load catalog=%t, error=%v; want loaded=%t", cat != nil, err, wantLoaded)
		}
		var syntax *tools.XMLError
		if errors.As(parseErr, &syntax) && !errors.As(err, &syntax) {
			t.Fatalf("Load did not preserve the XML error: %v", err)
		}
	})
}
