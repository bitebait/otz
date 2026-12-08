// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"errors"
	"testing"
)

func FuzzParseXML(f *testing.F) {
	for _, seed := range []string{
		`<items><item id="100"/></items>`,
		`<items><item id="100"`,
		`<?xml version="1.0" encoding="unsupported"?><items/>`,
		`<!DOCTYPE root [<!ENTITY a "&b;"><!ENTITY b "&a;">]><root>&a;</root>`,
		`<root id="1" id="2">&#xD800;</root>`,
		"<root>\xff</root>",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 8<<10 {
			t.Skip()
		}
		const path = "fuzz.xml"
		doc, err := ParseXML(path, data)
		if err != nil {
			var syntax *XMLError
			if !errors.As(err, &syntax) || syntax.Path != path || syntax.Line < 1 {
				t.Fatalf("expected an XML file and line, got %v", err)
			}
		} else if doc == nil || doc.Root == nil {
			t.Fatal("successful parse without a root")
		}
	})
}
