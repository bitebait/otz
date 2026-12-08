// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"encoding/xml"
	"fmt"
	"strings"
	"testing"
)

func FuzzXMLValueReaders(f *testing.F) {
	f.Add("café", int64(0), true)
	f.Add("世界", int64(-12), false)
	f.Add("a<&b", int64(13), true)
	f.Add("rounding", int64(1<<62|1<<38|1), true)
	f.Fuzz(func(t *testing.T, text string, value int64, explicit bool) {
		if len(text) > 256 {
			t.Skip()
		}
		text = strings.Map(func(r rune) rune {
			if r < ' ' || !validXMLCharacter(r) {
				return -1
			}
			return r
		}, text)
		var escaped strings.Builder
		if err := xml.EscapeText(&escaped, []byte(text)); err != nil {
			t.Fatal(err)
		}
		attribute, want := "", int64(42)
		if explicit {
			attribute = fmt.Sprintf(` amount="%d"`, value)
			want = value
		}
		data := `<!DOCTYPE root [<!ATTLIST root amount CDATA "42">]><root` +
			attribute + ` label="` + escaped.String() + `">` + escaped.String() + `<![CDATA[!]]></root>`
		doc, err := ParseXML("values.xml", []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		n := doc.Root
		if got, present := n.ReadInteger64("amount"); !present || got != want {
			t.Fatalf("integer attribute = %d, %v, want %d", got, present, want)
		}
		if got, present := n.ReadInteger("amount"); !present || got != int32(want) {
			t.Fatalf("narrow integer attribute = %d, %v, want %d", got, present, int32(want))
		}
		wantFloat := float32(float64(want))
		if got, present := n.ReadFloat("amount"); !present || got != wantFloat {
			t.Fatalf("float attribute = %v, %v, want %v", got, present, wantFloat)
		}
		if value, present := n.ReadInteger("missing"); present || value != 0 {
			t.Fatalf("absent attribute = %d, %v", value, present)
		}
		wantText := text
		var latin []byte
		for _, r := range text {
			if r > 255 {
				latin = nil
				break
			}
			latin = append(latin, byte(r))
		}
		if latin != nil {
			wantText = string(latin)
		}
		if got, present := n.ReadString("label"); !present || got != wantText {
			t.Fatalf("label = %q, %v, want %q", got, present, wantText)
		}
		if got, present := n.ReadContentString(); !present || got != wantText+"!" {
			t.Fatalf("text and CDATA = %q, %v, want %q", got, present, wantText+"!")
		}
	})
}
