// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// NodeType identifies an XML element, text node, or other parsed construct.
type NodeType uint8

const (
	ElementNode NodeType = 1
	TextNode    NodeType = 3
	CDataNode   NodeType = 4
	CommentNode NodeType = 8
)

// XMLAttr stores an attribute name and its decoded value.
type XMLAttr struct{ Name, Value string }

// XMLNode holds a parsed node and its children, attributes, and source line.
type XMLNode struct {
	Type     NodeType
	Name     string
	Content  string
	Attrs    []XMLAttr
	Children []*XMLNode
	Line     int
	defaults map[string]string
}

// XMLDoc holds the root element and the path of the parsed document.
type XMLDoc struct {
	Path string
	Root *XMLNode
}

// XMLError carries the parser's diagnostic and its source location.
type XMLError struct {
	Path      string
	Line, Col int
	Msg       string
}

// Error formats the parser diagnostic with the available file and line information.
func (e *XMLError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s: Line: %d, Info: %s", e.Path, e.Line, e.Msg)
	}
	return fmt.Sprintf("%s: Info: %s", e.Path, e.Msg)
}

// Parser diagnostics keep their literal text in XMLError.Msg.
type xmlDiagnostic string

// Error returns the diagnostic emitted by the parser.
func (d xmlDiagnostic) Error() string { return string(d) }

// LastXMLError includes the newline expected by the original diagnostic.
func LastXMLError(err error) string {
	var xe *XMLError
	if errors.As(err, &xe) {
		if xe.Line > 0 {
			return fmt.Sprintf("Line: %d, Info: %s\n", xe.Line, xe.Msg)
		}
		return "Info: " + xe.Msg + "\n"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return "Info: failed to load external entity \"" + pe.Path + "\"\n"
	}
	return "Info: " + err.Error() + "\n"
}

// ParseXMLFile parses a document and associates errors with its source path.
func ParseXMLFile(path string) (*XMLDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseXML(path, data)
}

// DTD text entities and defaults are supported with bounded expansion.
func ParseXML(path string, data []byte) (*XMLDoc, error) {
	tokens := newXMLTokenReader(path, data)

	var stack []*XMLNode
	var root *XMLNode
	var dtd *xmlDTD
	for {
		tok, off, err := tokens.next(dtd)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		line, _ := tokens.dec.InputPos()
		switch t := tok.(type) {
		case xml.Directive:
			if dtd != nil || root != nil {
				return nil, tokens.fail("Misplaced XML declaration")
			}
			dtd, err = parseXMLDTD(string(t), tokens.data[tokens.dec.InputOffset():])
			if err != nil {
				return nil, tokens.fail(err.Error())
			}
		case xml.StartElement:
			n := &XMLNode{Type: ElementNode, Name: qname(t.Name), Line: line}
			for _, a := range t.Attr {
				name := qname(a.Name)
				for _, o := range n.Attrs {
					if o.Name == name {
						return nil, tokens.fail("Attribute " + name + " redefined")
					}
				}
				n.Attrs = append(n.Attrs, XMLAttr{Name: name, Value: a.Value})
			}
			if dtd != nil {
				dtd.applyAttributes(n)
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, tokens.fail("Extra content at the end of the document")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, tokens.fail("Extra content at the end of the document")
			}
			top := stack[len(stack)-1]
			if top.Name != qname(t.Name) {
				return nil, tokens.fail(fmt.Sprintf("Opening and ending tag mismatch: %s line %d and %s", top.Name, top.Line, qname(t.Name)))
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(t)) != 0 {
					return nil, tokens.fail("Start tag expected, '<' not found")
				}
				continue
			}
			p := stack[len(stack)-1]
			if bytes.HasPrefix(tokens.data[off:], []byte("<![CDATA[")) {
				p.Children = append(p.Children, &XMLNode{Type: CDataNode, Name: "text", Content: string(t), Line: line})
			} else if k := len(p.Children); k > 0 && p.Children[k-1].Type == TextNode {
				p.Children[k-1].Content += string(t)
			} else {
				p.Children = append(p.Children, &XMLNode{Type: TextNode, Name: "text", Content: string(t), Line: line})
			}
		case xml.Comment:
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, &XMLNode{Type: CommentNode, Name: "comment", Content: string(t), Line: line})
			}
		case xml.ProcInst:
			if t.Target == "xml" && off != 0 {
				return nil, tokens.fail("Misplaced XML declaration")
			}
		}
	}
	if root == nil {
		return nil, tokens.fail("Document is empty")
	}
	if len(stack) > 0 {
		top := stack[len(stack)-1]
		return nil, tokens.fail(fmt.Sprintf("Premature end of data in tag %s line %d", top.Name, top.Line))
	}
	return &XMLDoc{Path: path, Root: root}, nil
}

type xmlTokenReader struct {
	path string
	data []byte
	dec  *xml.Decoder
}

func newXMLTokenReader(path string, data []byte) *xmlTokenReader {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	r := &xmlTokenReader{path: path, data: data, dec: xml.NewDecoder(bytes.NewReader(data))}
	r.dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		body, err := decodeXMLCharset(label, in)
		if err != nil {
			return nil, err
		}

		off := r.dec.InputOffset()
		r.data = append(bytes.Clone(r.data[:off]), body...)
		return bytes.NewReader(r.data[off:]), nil
	}
	return r
}

func (r *xmlTokenReader) fail(msg string) error {
	line, col := r.dec.InputPos()
	return &XMLError{Path: r.path, Line: line, Col: col, Msg: msg}
}

func (r *xmlTokenReader) next(dtd *xmlDTD) (xml.Token, int64, error) {
	off := r.dec.InputOffset()
	if dtd != nil {
		r.dec.Entity = dtd.textEntities
		if off < int64(len(r.data)) && r.data[off] == '<' {
			r.dec.Entity = dtd.attrEntities
		}
	}

	tok, err := r.dec.RawToken()
	if err == io.EOF {
		return nil, off, err
	}
	if err != nil {
		if se, ok := err.(*xml.SyntaxError); ok {
			_, col := r.dec.InputPos()
			return nil, off, &XMLError{Path: r.path, Line: se.Line, Col: col, Msg: se.Msg}
		}
		return nil, off, r.fail(err.Error())
	}

	if t, ok := tok.(xml.StartElement); ok {
		raw := r.data[off:r.dec.InputOffset()]
		if len(t.Attr) != 0 && bytes.ContainsAny(raw, "\t\r\n") {
			attrs, err := normalizedXMLAttrs(raw, r.dec.Entity)
			if err != nil {
				return nil, off, r.fail(err.Error())
			}
			t.Attr = attrs
			tok = t
		}
	}
	return tok, off, nil
}

func qname(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// Keep the five unmapped CP1252 controls as C1 values, matching libxml2.
var xmlCP1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8D, 'Ž', 0x8F,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9D, 'ž', 'Ÿ',
}

// Latin-9 inherits unmodified Latin-1 positions.
var xmlLatin9 = [256]rune{
	0xA4: '€', 0xA6: 'Š', 0xA8: 'š', 0xB4: 'Ž',
	0xB8: 'ž', 0xBC: 'Œ', 0xBD: 'œ', 0xBE: 'Ÿ',
}

func decodeXMLCharset(label string, in io.Reader) ([]byte, error) {
	var ascii, cp1252, latin9 bool
	switch strings.ToLower(label) {
	case "ascii", "us-ascii":
		ascii = true
	case "iso-8859-1", "latin1", "latin-1", "iso8859-1":
	case "iso-8859-15":
		latin9 = true
	case "windows-1252", "cp1252":
		cp1252 = true
	default:
		return nil, fmt.Errorf("unsupported encoding %q", label)
	}
	b, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	if ascii {
		for i, c := range b {
			if c >= utf8.RuneSelf {
				return nil, fmt.Errorf("non-ASCII byte 0x%02X at byte %d after XML declaration", c, i+1)
			}
		}
		return b, nil
	}
	out := make([]byte, 0, len(b))
	for _, c := range b {
		ch := rune(c)
		switch {
		case cp1252 && c >= 0x80 && c <= 0x9F:
			ch = xmlCP1252[c-0x80]
		case latin9 && xmlLatin9[c] != 0:
			ch = xmlLatin9[c]
		}
		out = utf8.AppendRune(out, ch)
	}
	return out, nil
}

func normalizedXMLAttrs(raw []byte, entities map[string]string) ([]xml.Attr, error) {
	tag := make([]byte, 0, len(raw))
	var quote byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == quote {
			quote = 0
		} else if quote == 0 && (c == '\'' || c == '"') {
			quote = c
		} else if quote != 0 && (c == '\t' || c == '\r' || c == '\n') {
			if c == '\r' && i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
			c = ' '
		}
		tag = append(tag, c)
	}
	dec := xml.NewDecoder(bytes.NewReader(tag))
	dec.Entity = entities
	tok, err := dec.RawToken()
	if err != nil {
		return nil, err
	}
	start, ok := tok.(xml.StartElement)
	if !ok {
		return nil, xmlDiagnostic("Invalid XML start tag")
	}
	return start.Attr, nil
}

const (
	xmlSpace             = " \t\r\n"
	xmlDTDSizeLimit      = 64 << 10
	xmlEntitySizeLimit   = 8 << 10
	xmlEntityDepthLimit  = 16
	xmlDTDExpansionLimit = 1 << 20
	errXMLDTDLimit       = xmlDiagnostic("DTD expansion limit exceeded")
)

var (
	xmlEndLines        = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	xmlAttributeSpaces = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ")
)

type xmlDTDAttributes struct {
	tokenized map[string]bool
	defaults  map[string]string
}

type xmlDTD struct {
	textEntities map[string]string
	attrEntities map[string]string
	attributes   map[string]*xmlDTDAttributes
	remaining    int
}

func parseXMLDTD(directive string, rest []byte) (*xmlDTD, error) {
	if len(directive) > xmlDTDSizeLimit {
		return nil, errXMLDTDLimit
	}
	header, subset, hasSubset := strings.Cut(directive, "[")
	words := strings.Fields(header)
	if len(words) > 2 && words[0] == "DOCTYPE" {
		return nil, xmlDiagnostic("External DTDs are not supported")
	}
	if len(words) != 2 || words[0] != "DOCTYPE" || !xmlDTDName(words[1]) {
		return nil, xmlDiagnostic("Invalid DOCTYPE declaration")
	}
	dtd := &xmlDTD{
		textEntities: make(map[string]string), attrEntities: make(map[string]string),
		attributes: make(map[string]*xmlDTDAttributes), remaining: xmlDTDExpansionLimit,
	}
	if !hasSubset {
		return dtd, nil
	}
	subset, ok := strings.CutSuffix(strings.TrimRight(subset, xmlSpace), "]")
	if !ok {
		return nil, xmlDiagnostic("Invalid internal DTD subset")
	}
	entities := make(map[string]string)
	dec := xml.NewDecoder(strings.NewReader(subset))
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.Directive:
			r := xmlDTDReader{rest: string(t)}
			switch r.word() {
			case "ENTITY":
				name := r.word()
				value, ok := r.literal()
				if !xmlDTDName(name) || !ok || strings.Contains(value, "%") || strings.Trim(r.rest, xmlSpace) != "" {
					return nil, xmlDiagnostic("Only internal general text entities are supported")
				}
				if _, exists := entities[name]; !exists {
					entities[name] = value
				}
			case "ATTLIST":
				if err := dtd.parseAttributeList(&r); err != nil {
					return nil, err
				}
			case "ELEMENT": // xmlParseFile skips content-model validation.
				if !xmlDTDName(r.word()) || strings.Contains(r.rest, "%") || strings.Trim(r.rest, xmlSpace) == "" {
					return nil, xmlDiagnostic("Invalid DTD element declaration")
				}
			default:
				return nil, xmlDiagnostic("Unsupported internal DTD declaration")
			}
		case xml.CharData:
			if len(bytes.Trim(t, xmlSpace)) != 0 {
				return nil, xmlDiagnostic("Unexpected text or parameter entity in internal DTD")
			}
		case xml.Comment, xml.ProcInst:
		default:
			return nil, xmlDiagnostic("Invalid internal DTD declaration")
		}
	}
	if err := dtd.expandEntities(entities); err != nil {
		return nil, err
	}
	if err := dtd.expandDefaults(); err != nil {
		return nil, err
	}
	if err := dtd.limitEntityUses(rest); err != nil {
		return nil, err
	}
	return dtd, nil
}

type xmlDTDReader struct{ rest string }

func (r *xmlDTDReader) word() string {
	r.rest = strings.TrimLeft(r.rest, xmlSpace)
	end := strings.IndexAny(r.rest, xmlSpace+"('\"")
	if end < 0 {
		end = len(r.rest)
	}
	word := r.rest[:end]
	r.rest = r.rest[end:]
	return word
}

func (r *xmlDTDReader) literal() (string, bool) {
	r.rest = strings.TrimLeft(r.rest, xmlSpace)
	if len(r.rest) == 0 || (r.rest[0] != '\'' && r.rest[0] != '"') {
		return "", false
	}
	value, rest, ok := strings.Cut(r.rest[1:], r.rest[:1])
	r.rest = rest
	return value, ok
}

func xmlDTDName(name string) bool {
	dec := xml.NewDecoder(strings.NewReader("<" + name + "/>"))
	tok, err := dec.RawToken()
	start, ok := tok.(xml.StartElement)
	return err == nil && ok && qname(start.Name) == name && len(start.Attr) == 0
}

func (d *xmlDTD) parseAttributeList(r *xmlDTDReader) error {
	element := r.word()
	if !xmlDTDName(element) {
		return xmlDiagnostic("Invalid DTD attribute list")
	}
	decl := d.attributes[element]
	if decl == nil {
		decl = &xmlDTDAttributes{tokenized: make(map[string]bool), defaults: make(map[string]string)}
		d.attributes[element] = decl
	}
	for strings.Trim(r.rest, xmlSpace) != "" {
		name := r.word()
		if !xmlDTDName(name) {
			return xmlDiagnostic("Invalid DTD attribute name")
		}
		kind := r.word()
		switch kind {
		case "CDATA", "ID", "IDREF", "IDREFS", "ENTITY", "ENTITIES", "NMTOKEN", "NMTOKENS":
		case "", "NOTATION":
			values, rest, ok := strings.Cut(strings.TrimLeft(r.rest, xmlSpace), ")")
			if !ok || !strings.HasPrefix(values, "(") || strings.Contains(values, "%") {
				return xmlDiagnostic("Invalid DTD attribute type")
			}
			r.rest = rest
		default:
			return xmlDiagnostic("Invalid DTD attribute type")
		}
		var value string
		var hasDefault bool
		switch r.word() {
		case "#REQUIRED", "#IMPLIED":
		case "", "#FIXED":
			value, hasDefault = r.literal()
			if !hasDefault || strings.Contains(value, "<") {
				return xmlDiagnostic("Invalid DTD attribute default")
			}
		default:
			return xmlDiagnostic("Invalid DTD attribute default")
		}
		if _, exists := decl.tokenized[name]; !exists {
			decl.tokenized[name] = kind != "CDATA"
			if hasDefault {
				decl.defaults[name] = value
			}
		}
	}
	return nil
}

func collapseXMLSpaces(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' }), " ")
}

func (d *xmlDTD) applyAttributes(n *XMLNode) {
	decl := d.attributes[n.Name]
	if decl == nil {
		return
	}
	n.defaults = decl.defaults
	for i := range n.Attrs {
		a := &n.Attrs[i]
		if decl.tokenized[a.Name] {
			a.Value = collapseXMLSpaces(a.Value)
		}
	}
}

func (d *xmlDTD) expandEntities(raw map[string]string) error {
	heights := make(map[string]int)
	var resolve func(string, int) error
	resolve = func(name string, depth int) error {
		if depth > xmlEntityDepthLimit || depth+heights[name]-1 > xmlEntityDepthLimit {
			return errXMLDTDLimit
		}
		if heights[name] < 0 {
			return xmlDiagnostic("Recursive internal XML entity")
		}
		if heights[name] != 0 {
			return nil
		}
		value, ok := raw[name]
		if !ok {
			return xmlDiagnostic(fmt.Sprintf("Undeclared XML entity %q", name))
		}
		heights[name] = -1

		value, err := mapXMLReferences(xmlEndLines.Replace(value), func(ref string) (string, error) {
			if strings.HasPrefix(ref, "#") {
				return xmlCharacterReference(ref)
			}
			return "&" + ref + ";", nil
		})
		if err != nil {
			return err
		}
		if strings.Contains(value, "<") || strings.Contains(value, "]]>") {
			return xmlDiagnostic("Markup in internal XML entities is not supported")
		}
		height := 1
		text, err := mapXMLReferences(xmlEndLines.Replace(value), func(ref string) (string, error) {
			if s, ok, err := xmlLiteralReference(ref); ok {
				return s, err
			}
			if err := resolve(ref, depth+1); err != nil {
				return "", err
			}
			height = max(height, 1+heights[ref])
			return d.textEntities[ref], nil
		})
		if err != nil {
			return err
		}
		attr, err := mapXMLReferences(xmlAttributeSpaces.Replace(value), func(ref string) (string, error) {
			if s, ok, err := xmlLiteralReference(ref); ok {
				return s, err
			}
			return d.attrEntities[ref], nil
		})
		if err != nil {
			return err
		}
		d.remaining -= len(text) + len(attr)
		if d.remaining < 0 {
			return errXMLDTDLimit
		}
		d.textEntities[name], d.attrEntities[name] = text, attr
		heights[name] = height
		return nil
	}
	for name := range raw {
		if err := resolve(name, 1); err != nil {
			return err
		}
	}
	return nil
}

func (d *xmlDTD) expandDefaults() error {
	// xmlGetProp consults DTD defaults even without XML_PARSE_DTDATTR.

	resolve := func(ref string) (string, error) {
		if s, ok, err := xmlLiteralReference(ref); ok {
			if s == "&" {
				s = "&#38;"
			}
			return s, err
		}
		if _, ok := d.textEntities[ref]; !ok {
			return "", xmlDiagnostic(fmt.Sprintf("Undeclared XML entity %q", ref))
		}
		return "&" + ref + ";", nil
	}
	for _, decl := range d.attributes {
		for name, raw := range decl.defaults {
			value, err := mapXMLReferences(xmlAttributeSpaces.Replace(raw), resolve)
			if err != nil {
				return err
			}
			if decl.tokenized[name] {
				value = collapseXMLSpaces(value)
			}
			decl.defaults[name] = value
		}
	}
	return nil
}

// Bound combined entity expansion before passing replacements to the decoder.

func (d *xmlDTD) limitEntityUses(data []byte) error {
	if len(d.textEntities) == 0 {
		return nil
	}
	for {
		_, rest, ok := bytes.Cut(data, []byte("&"))
		if !ok {
			return nil
		}
		data = rest
		end := bytes.IndexAny(data, ";&<>\"'"+xmlSpace)
		if end < 0 {
			return nil
		}
		if data[end] == ';' {
			name := data[:end]
			if value, found := d.textEntities[string(name)]; found {
				d.remaining -= max(1, len(value), len(d.attrEntities[string(name)]))
				if d.remaining < 0 {
					return errXMLDTDLimit
				}
			}
			data = data[end+1:]
		}
	}
}

func mapXMLReferences(value string, resolve func(string) (string, error)) (string, error) {
	var out strings.Builder
	for {
		literal, rest, found := strings.Cut(value, "&")
		if out.Len()+len(literal) > xmlEntitySizeLimit {
			return "", errXMLDTDLimit
		}
		if !utf8.ValidString(literal) || strings.ContainsFunc(literal, func(r rune) bool { return !validXMLCharacter(r) }) {
			return "", xmlDiagnostic("Invalid character in XML entity or attribute default")
		}
		out.WriteString(literal)
		if !found {
			return out.String(), nil
		}
		ref, rest, found := strings.Cut(rest, ";")
		if !found || ref == "" || strings.ContainsAny(ref, "&<>\"'"+xmlSpace) {
			return "", xmlDiagnostic("Invalid character reference in DTD")
		}
		s, err := resolve(ref)
		if err != nil {
			return "", err
		}
		if out.Len()+len(s) > xmlEntitySizeLimit {
			return "", errXMLDTDLimit
		}
		out.WriteString(s)
		value = rest
	}
}

func xmlLiteralReference(ref string) (string, bool, error) {
	switch ref {
	case "lt":
		return "<", true, nil
	case "gt":
		return ">", true, nil
	case "amp":
		return "&", true, nil
	case "apos":
		return "'", true, nil
	case "quot":
		return "\"", true, nil
	}
	if strings.HasPrefix(ref, "#") {
		s, err := xmlCharacterReference(ref)
		return s, true, err
	}
	return "", false, nil
}

func xmlCharacterReference(ref string) (string, error) {
	digits := ref[1:]
	base := 10
	if s, ok := strings.CutPrefix(digits, "x"); ok {
		digits, base = s, 16
	}
	n, err := strconv.ParseUint(digits, base, 32)
	if err != nil || !validXMLCharacter(rune(n)) {
		return "", xmlDiagnostic("Invalid XML character reference")
	}
	return string(rune(n)), nil
}

func validXMLCharacter(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xd7ff ||
		r >= 0xe000 && r <= 0xfffd || r >= 0x10000 && r <= utf8.MaxRune
}

// Is reports whether the node is an element with the given name.
func (n *XMLNode) Is(name string) bool { return n.Type == ElementNode && n.Name == name }

// NameIs compares the stored name regardless of node type.
func (n *XMLNode) NameIs(name string) bool { return n.Name == name }

// Prop looks up an element attribute, including defaults from the document type declaration.
func (n *XMLNode) Prop(name string) (string, bool) {
	if n == nil || n.Type != ElementNode {
		return "", false
	}
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	v, ok := n.defaults[name]
	return v, ok
}

// ReadInteger reads an attribute as an int32 and reports whether it was present.
func (n *XMLNode) ReadInteger(tag string) (int32, bool) {
	v, ok := n.Prop(tag)
	if !ok {
		return 0, false
	}
	return Atoi(v), true
}

// ReadInteger64 reads an attribute as an int64 and reports whether it was present.
func (n *XMLNode) ReadInteger64(tag string) (int64, bool) {
	v, ok := n.Prop(tag)
	if !ok {
		return 0, false
	}
	return Atoll(v), true
}

// ReadFloat reads an attribute as a float64 and reports whether it was present.
func (n *XMLNode) ReadFloat(tag string) (float32, bool) {
	v, ok := n.Prop(tag)
	if !ok {
		return 0, false
	}
	return float32(Atof(v)), true
}

// ReadString falls back to UTF-8 when Latin-1 conversion fails.
func (n *XMLNode) ReadString(tag string) (string, bool) {
	v, ok := n.Prop(tag)
	if !ok {
		return "", false
	}
	return toLatin1OrSame(v), true
}

func toLatin1OrSame(v string) string {
	if s, ok := UTF8ToLatin1(v); ok {
		return s
	}
	return v
}

// ContentString joins descendant text and CDATA for elements and returns the content of other nodes.
func (n *XMLNode) ContentString() string {
	if n.Type != ElementNode {
		return n.Content
	}
	var sb strings.Builder
	var walk func(*XMLNode)
	walk = func(x *XMLNode) {
		for _, c := range x.Children {
			switch c.Type {
			case TextNode, CDataNode:
				sb.WriteString(c.Content)
			case ElementNode:
				walk(c)
			}
		}
	}
	walk(n)
	return sb.String()
}

// ReadContentString returns the node text in Latin-1 when representable and in UTF-8 otherwise.
func (n *XMLNode) ReadContentString() (string, bool) {
	return toLatin1OrSame(n.ContentString()), true
}

// ParseContentString uses the longest text or CDATA node.
func ParseContentString(nodes []*XMLNode, value *string) bool {
	result := false
	for _, n := range nodes {
		if n.Name != "text" && n.Type != CDataNode {
			continue
		}
		cmp, _ := n.ReadContentString()
		cmp = TrimLeft(cmp, "\r")
		cmp = TrimLeft(cmp, "\n")
		cmp = TrimLeft(cmp, " ")
		if len(cmp) > len(*value) {
			*value = cmp
			result = true
		}
	}
	return result
}
