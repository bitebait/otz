// SPDX-License-Identifier: GPL-3.0-or-later

package protostatus

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type xmlAttr struct{ name, value string }

type xmlElem struct {
	name     string
	attrs    []xmlAttr
	children []*xmlElem
	// hasText distinguishes an empty text node from an absent node.
	text    string
	hasText bool
}

// xmlCString matches c_str() at the libxml2 boundary.
func xmlCString(s string) string {
	text, _, _ := strings.Cut(s, "\x00")
	return text
}

func (e *xmlElem) attr(name, value string) *xmlElem {
	e.attrs = append(e.attrs, xmlAttr{name, xmlCString(value)})
	return e
}

// xmlDocString matches unformatted xmlDocDumpMemory without an encoding declaration.
func xmlDocString(root *xmlElem) string {
	var sb strings.Builder
	sb.WriteString("<?xml version=\"1.0\"?>\n")
	root.write(&sb)
	sb.WriteString("\n")
	return sb.String()
}

func (e *xmlElem) write(sb *strings.Builder) {
	sb.WriteByte('<')
	sb.WriteString(e.name)
	for _, a := range e.attrs {
		sb.WriteByte(' ')
		sb.WriteString(a.name)
		sb.WriteString("=\"")
		escapeXML(sb, a.value, true)
		sb.WriteByte('"')
	}
	if len(e.children) == 0 && !e.hasText {
		sb.WriteString("/>")
		return
	}
	sb.WriteByte('>')
	if e.hasText {
		escapeXML(sb, e.text, false)
	}
	for _, c := range e.children {
		c.write(sb)
	}
	sb.WriteString("</")
	sb.WriteString(e.name)
	sb.WriteByte('>')
}

// Attribute and text escaping follow separate libxml2 rules.
func escapeXML(sb *strings.Builder, s string, attr bool) {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '<':
			sb.WriteString("&lt;")
		case c == '>':
			sb.WriteString("&gt;")
		case c == '&':
			sb.WriteString("&amp;")
		case c == '\r':
			sb.WriteString("&#13;")
		case attr && c == '"':
			sb.WriteString("&quot;")
		case attr && c == '\n':
			sb.WriteString("&#10;")
		case attr && c == '\t':
			sb.WriteString("&#9;")
		case c < 0x80:
			sb.WriteByte(c)
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size <= 1 {
				r, size = 0xFFFD, 1
			}
			sb.WriteString("&#x")
			sb.WriteString(strings.ToUpper(strconv.FormatInt(int64(r), 16)))
			sb.WriteByte(';')
			i += size
			continue
		}
		i++
	}
}
