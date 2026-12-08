// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"errors"
	"strings"
	"testing"
)

func TestXMLInternalDTD(t *testing.T) {
	const input = `<!DOCTYPE groups [
		<!ELEMENT groups (group*)>
		<!ELEMENT group (#PCDATA)>
		<!ENTITY title "Game &amp; team">
		<!ENTITY full "&title; &#65;">
		<!ENTITY title "ignored duplicate">
		<!ATTLIST group id CDATA "53" category (basic|staff) #FIXED "staff"
			alias CDATA "&title;" flags NMTOKENS "  a   b  " extra CDATA #IMPLIED>
	]><groups><group name="&full;">P &full;</group><group id="3" category="basic"/></groups>`
	doc, err := ParseXML("groups.xml", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	first, second := doc.Root.Children[0], doc.Root.Children[1]
	for _, tc := range []struct {
		node       *XMLNode
		attr, want string
	}{
		{first, "name", "Game & team A"},
		{first, "category", "staff"},
		{first, "alias", "&title;"},
		{first, "flags", "a b"},
		{second, "category", "basic"},
	} {
		if got, ok := tc.node.Prop(tc.attr); !ok || got != tc.want {
			t.Errorf("%s = %q (%t), want %q", tc.attr, got, ok, tc.want)
		}
	}
	if id, ok := first.ReadInteger("id"); !ok || id != 53 {
		t.Errorf("default ID = %d (%t)", id, ok)
	}
	if id, ok := second.ReadInteger("id"); !ok || id != 3 {
		t.Errorf("explicit ID = %d (%t)", id, ok)
	}
	if _, ok := first.Prop("extra"); ok {
		t.Error("#IMPLIED created an attribute")
	}
	if got := first.ContentString(); got != "P Game & team A" {
		t.Errorf("content = %q", got)
	}
}

func TestXMLDTDRejectsUnsupportedAndOverLimitDeclarations(t *testing.T) {
	for _, tc := range []struct{ name, input, cause string }{
		{"external subset", `<!DOCTYPE x SYSTEM "urn:fixture:external"><x/>`, "External DTDs are not supported"},
		{"external entity", `<!DOCTYPE x [<!ENTITY ext SYSTEM "urn:fixture:external">]><x/>`, "Only internal general text entities are supported"},
		{"parameter entity", `<!DOCTYPE x [<!ENTITY % value "fixture">]><x/>`, "Only internal general text entities are supported"},
		{"recursive entity", `<!DOCTYPE x [<!ENTITY value "&value;">]><x/>`, "Recursive internal XML entity"},
		{"oversize value", `<!DOCTYPE x [<!ENTITY value "` + strings.Repeat("a", xmlEntitySizeLimit+1) + `">]><x/>`, "DTD expansion limit exceeded"},
		{"document budget", `<!DOCTYPE x [<!ENTITY value "` + strings.Repeat("a", 4096) + `">]><x>` + strings.Repeat("&value;", 256) + `</x>`, "DTD expansion limit exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := ParseXML("fixture.xml", []byte(tc.input))
			var xe *XMLError
			if doc != nil || !errors.As(err, &xe) || xe.Path != "fixture.xml" || xe.Line != 1 || xe.Msg != tc.cause {
				t.Fatalf("expected invalid XML with position and reason %q, got %v", tc.cause, err)
			}
			if got := LastXMLError(err); got != "Line: 1, Info: "+tc.cause+"\n" {
				t.Errorf("diagnostic = %q", got)
			}
		})
	}
}

func TestXMLWindows1252(t *testing.T) {
	const encoded = "\x80\x81\x82\x83\x84\x85\x86\x87\x88\x89\x8a\x8b\x8c\x8d\x8e\x8f" +
		"\x90\x91\x92\x93\x94\x95\x96\x97\x98\x99\x9a\x9b\x9c\x9d\x9e\x9f"
	const expected = "€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ"
	for _, label := range []string{"windows-1252", "CP1252"} {
		t.Run(label, func(t *testing.T) {
			input := `<?xml version="1.0" encoding="` + label + `"?><group name="` + encoded +
				`" note="A` + "\t\x80" + `"><` + "\x8a" + `/>` + encoded + `<![CDATA[` + "\x80" + `]]></group>`
			doc, err := ParseXML("windows.xml", []byte(input))
			if err != nil {
				t.Fatal(err)
			}
			root := doc.Root
			if got, ok := root.ReadString("name"); !ok || got != expected {
				t.Errorf("name = %q (%t)", got, ok)
			}
			if got, _ := root.Prop("note"); got != "A €" {
				t.Errorf("note = %q", got)
			}
			if got, _ := root.ReadContentString(); got != expected+"€" {
				t.Errorf("content = %q", got)
			}
			if len(root.Children) != 3 || root.Children[0].Name != "Š" || root.Children[2].Type != CDataNode {
				t.Errorf("element and CDATA should retain their nodes after transcoding: %+v", root.Children)
			}
		})
	}
}

func TestXMLASCII(t *testing.T) {
	for _, label := range []string{"ASCII", "us-ascii"} {
		t.Run(label, func(t *testing.T) {
			const path = "ascii.xml"
			prefix := `<?xml version="1.0" encoding="` + label + `"?>`
			doc, err := ParseXML(path, []byte(prefix+`<group name="A &#x20AC;"/>`))
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := doc.Root.Prop("name"); got != "A €" {
				t.Errorf("name = %q", got)
			}
			for _, value := range []string{"\x80", "é"} {
				_, err := ParseXML(path, []byte(prefix+`<group>`+value+`</group>`))
				var xe *XMLError
				if !errors.As(err, &xe) || xe.Path != path || xe.Line < 1 || xe.Col < 1 ||
					!strings.Contains(xe.Msg, "non-ASCII byte") {
					t.Errorf("ASCII accepted %q or reported an incorrect diagnostic: %v", value, err)
				}
			}
		})
	}
}

func TestXMLLatin9(t *testing.T) {
	const encoded = "A\xa4\xa5\xa6\xa8\xb4\xb8\xbc\xbd\xbe\xe9"
	const expected = "A€¥ŠšŽžŒœŸé"
	input := `<?xml version="1.0" encoding="ISO-8859-15"?><group name="` + encoded + `"><![CDATA[` + encoded + `]]></group>`
	doc, err := ParseXML("latin9.xml", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := doc.Root.ReadString("name"); got != expected {
		t.Errorf("name = %q, want %q", got, expected)
	}
	if got := doc.Root.ContentString(); got != expected {
		t.Errorf("CDATA = %q, want %q", got, expected)
	}
}

func TestXMLAttributeWhitespace(t *testing.T) {
	const input = "<!DOCTYPE group [<!ENTITY title 'Game\tteam&#10;other'>" +
		"<!ATTLIST group tokens NMTOKENS #IMPLIED default CDATA 'a\tb&#10;c'>]>\n" +
		"<group name='a\tb\rc\nd\r\ne&#9;f&#10;g&#13;h' title=\"&title;\"" +
		" tokens='  a&#32;  b&#10; c  '><![CDATA[\tkeep\n]]></group>"
	doc, err := ParseXML("spaces.xml", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"name": "a b c d e\tf\ng\rh", "title": "Game team other",
		"tokens": "a b\n c", "default": "a b\nc",
	} {
		if got, _ := doc.Root.Prop(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got := doc.Root.ContentString(); got != "\tkeep\n" {
		t.Errorf("CDATA = %q", got)
	}
}
