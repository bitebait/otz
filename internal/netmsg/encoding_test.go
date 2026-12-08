// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"bytes"
	"strings"
	"testing"
)

func TestEncodeClientTextLanguages(t *testing.T) {
	for _, tc := range []struct {
		name         string
		text, latin1 string
	}{
		{name: "portuguese", text: "A\u00e7\u00e3o, cora\u00e7\u00e3o, voc\u00ea, \u00e9", latin1: "A\xe7\xe3o, cora\xe7\xe3o, voc\xea, \xe9"},
		{name: "portuguese legacy", text: "Ol\xe1", latin1: "Ol\xe1"},
		{name: "spanish", text: "\u00a1Espa\u00f1a! \u00bfNi\u00f1o?", latin1: "\xa1Espa\xf1a! \xbfNi\xf1o?"},
		{name: "french", text: "\u00c9t\u00e9, c\u0153ur, \u0153uvre, \u0178", latin1: "\xc9t\xe9, coeur, oeuvre, Y"},
		{name: "german", text: "\u00dcbergr\u00f6\u00dfentr\u00e4ger \u201eHallo\u201c", latin1: "\xdcbergr\xf6\xdfentr\xe4ger \"Hallo\""},
		{name: "polish", text: "Za\u017c\u00f3\u0142\u0107 g\u0119\u015bl\u0105 ja\u017a\u0144", latin1: "Za?\xf3?? g??l? ja??"},
		{name: "russian", text: "Привет мир", latin1: "?????? ???"},
		{name: "cjk", text: "日本語 中文 한국어", latin1: "??? ?? ???"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := EncodeClientText(tc.text, false); got != tc.text {
				t.Fatalf("raw = %q, want the original bytes", got)
			}
			got := EncodeClientText(tc.text, true)
			if got != tc.latin1 {
				t.Fatalf("latin1 = %q, want %q", got, tc.latin1)
			}
			if len(got) > len(tc.text) {
				t.Fatalf("latin1 length %d exceeds input %d", len(got), len(tc.text))
			}
		})
	}
}

func TestEncodeClientTextTypographic(t *testing.T) {
	in := "—–“”‘’…•€™"
	want := "--\"\"''...*EURTM"
	got := EncodeClientText(in, true)
	if got != want {
		t.Fatalf("punctuation = %q, want %q", got, want)
	}
	if len(got) > len(in) {
		t.Fatalf("latin1 length %d exceeds input %d", len(got), len(in))
	}
	if EncodeClientText("plain ASCII", true) != "plain ASCII" {
		t.Fatal("ASCII input was copied into a new string")
	}
}

func TestEncodeClientTextMixedAndInvalidUTF8(t *testing.T) {
	mixed := "Po\xe7\xe3o \xe2\x80\x94 ok"
	if got, want := EncodeClientText(mixed, true), "Po\xe7\xe3o - ok"; got != want {
		t.Fatalf("mixed = %q, want %q", got, want)
	}
	withNUL := "Ol\xc3\xa1\x00\xe2\x80\x94fim"
	if got, want := EncodeClientText(withNUL, true), "Ol\xe1\x00-fim"; got != want {
		t.Fatalf("encoded NUL = %q, want %q", got, want)
	}
	if len(EncodeClientText(withNUL, true)) > len(withNUL) {
		t.Fatal("NUL sample grew")
	}
}

func TestOutputMessagePutTextLimitsAndPoolReset(t *testing.T) {
	m := GetOutputMessage()
	t.Cleanup(m.Release)
	m.SetClientLatin1(true)
	m.PutText("Ol\xc3\xa1\x00\xe2\x80\x94fim")
	if got, want := readString(t, m.OutputBuffer()), "Ol\xe1"; got != want {
		t.Fatalf("truncated = %q, want %q", got, want)
	}

	long := strings.Repeat("\u00e7", 5000)
	rawMsg := GetOutputMessage()
	t.Cleanup(rawMsg.Release)
	rawMsg.PutText(long)
	if rawMsg.Size() != 0 {
		t.Fatalf("raw oversized text wrote %d bytes", rawMsg.Size())
	}
	latinMsg := GetOutputMessage()
	t.Cleanup(latinMsg.Release)
	latinMsg.SetClientLatin1(true)
	latinMsg.PutText(long)
	if got, want := readString(t, latinMsg.OutputBuffer()), strings.Repeat("\xe7", 5000); got != want {
		t.Fatalf("latin1 oversized text length = %d, want %d", len(got), len(want))
	}

	ascii := strings.Repeat("a", MaxStringSize+1)
	for _, enabled := range []bool{false, true} {
		msg := GetOutputMessage()
		t.Cleanup(msg.Release)
		msg.SetClientLatin1(enabled)
		msg.PutText(ascii)
		if msg.Size() != 0 {
			t.Fatalf("latin1=%v wrote %d bytes past the string limit", enabled, msg.Size())
		}
	}

	m.SetClientLatin1(true)
	m.Free()
	if m.ClientLatin1() {
		t.Fatal("Free kept the latin1 flag")
	}
	m.SetClientLatin1(true)
	m.Release()
	again := GetOutputMessage()
	t.Cleanup(again.Release)
	if again.ClientLatin1() {
		t.Fatal("pooled message kept the latin1 flag")
	}
}

func readString(t *testing.T, payload []byte) string {
	t.Helper()
	if len(payload) < 2 {
		t.Fatalf("short string payload %x", payload)
	}
	n := int(payload[0]) | int(payload[1])<<8
	if 2+n > len(payload) {
		t.Fatalf("string length %d exceeds %d", n, len(payload)-2)
	}
	if !bytes.Equal(payload[2+n:], nil) && len(payload) != 2+n {
		t.Fatalf("payload has %d trailing bytes", len(payload)-(2+n))
	}
	return string(payload[2 : 2+n])
}

func TestNameBytesProjectsWithoutSubstitution(t *testing.T) {
	for _, tc := range []struct {
		name   string
		in     string
		want   string
		latin1 bool
	}{
		{name: "raw keeps bytes", in: "Jos\u00e9\u65e5", want: "Jos\u00e9\u65e5"},
		{name: "projects", in: "Jos\u00e9", want: "Jos\xe9", latin1: true},
		{name: "keeps a name outside latin1", in: "\u65e5", want: "\u65e5", latin1: true},
		{name: "keeps a ligature", in: "\u0153", want: "\u0153", latin1: true},
		{name: "keeps a legacy byte", in: "\xe9", want: "\xe9", latin1: true},
		{name: "projects a valid sequence", in: "\u00e9", want: "\xe9", latin1: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := GetOutputMessage()
			t.Cleanup(m.Release)
			m.SetClientLatin1(tc.latin1)
			if got := m.NameBytes(tc.in); got != tc.want {
				t.Fatalf("NameBytes(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	m := GetOutputMessage()
	t.Cleanup(m.Release)
	m.SetClientLatin1(true)
	if m.EncodeText("\u0153") == m.NameBytes("\u0153") || m.EncodeText("\u20ac") == m.NameBytes("\u20ac") {
		t.Fatal("name projection used the display fallback")
	}
}
