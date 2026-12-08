// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import "testing"

func TestXMLLiteralAttributeWhitespace(t *testing.T) {
	const input = "<group name=\"a\tb\rc\nd\r\ne\"/>"
	doc, err := ParseXML("group.xml", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	const want = "a b c d e"
	if got, ok := doc.Root.Prop("name"); !ok || got != want {
		t.Fatalf("name attribute = %q (%t), want %q", got, ok, want)
	}
}
