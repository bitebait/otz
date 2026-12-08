// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// GameServer stores its IPv4 address in network byte order.
type GameServer struct {
	ID                     uint32
	Name, Address          string
	IPv4                   [4]byte
	VersionMin, VersionMax uint32
	Port                   uint32
}

// GameServers indexes the available worlds by their configured IDs.
type GameServers struct {
	byID map[uint32]GameServer
}

// Len counts the configured worlds.
func (g *GameServers) Len() int { return len(g.byID) }

// Lookup retrieves the world with the given ID.
func (g *GameServers) Lookup(id uint32) (GameServer, bool) {
	server, ok := g.byID[id]
	return server, ok
}

// LoadGameServers reads world addressing and protocol settings from the server list.
func LoadGameServers(path string) (*GameServers, []Warning, error) {
	const (
		warning   = "[Warning - GameServers::loadFromXml] "
		failure   = "[Error - GameServers::loadFromXml] "
		malformed = failure + "Malformed servers file."
	)
	var w warner
	data, err := os.ReadFile(path)
	var doc *tools.XMLDoc
	if err == nil {
		doc, err = tools.ParseXML(path, data)
	}
	if err != nil {
		w.warn(warning + "Cannot load servers file.")
		w.warn("%s", tools.LastXMLError(err))
		return nil, w.list, err
	}
	if gameServerLocalName(doc.Root.Name, false, doc.Root) != "servers" {
		w.warn(malformed)
		return nil, w.list, &tools.XMLError{Path: path, Line: doc.Root.Line, Msg: malformed}
	}

	out := &GameServers{byID: make(map[uint32]GameServer)}
	var localDefaults *tools.XMLNode
	for _, child := range doc.Root.Children {
		if gameServerLocalName(child.Name, false, child, doc.Root) != "server" {
			continue
		}
		node := child
		if node.Name != "server" {
			if localDefaults == nil {
				localDefaults, err = gameServerLocalDefaults(path, data)
				if err != nil {
					w.warn(warning + "Cannot load servers file.")
					w.warn("%s", tools.LastXMLError(err))
					return nil, w.list, err
				}
			}
			props := *localDefaults
			props.Attrs = node.Attrs
			node = &props
		}
		// xmlGetProp matches local attribute names and ignores namespace declarations.
		for i, attr := range node.Attrs {
			if attr.Name != "xmlns" && !strings.HasPrefix(attr.Name, "xmlns:") {
				node.Attrs[i].Name = gameServerLocalName(attr.Name, true, child, doc.Root)
			}
		}
		value, ok := node.ReadInteger("id")
		if !ok {
			w.warn(failure + "Missing id, skipping")
			continue
		}
		id := uint32(value)
		if _, exists := out.byID[id]; exists {
			w.warn(failure+"Duplicate server id %d, skipping", id)
			continue
		}
		missing := func(attribute string) {
			w.warn(warning+"Missing %s for server %d, using default", attribute, id)
		}
		number := func(attribute string, fallback uint32) uint32 {
			if value, ok := node.ReadInteger(attribute); ok {
				return uint32(value)
			}
			missing(attribute)
			return fallback
		}

		name, ok := node.ReadString("name")
		if !ok {
			missing("name")
			name = fmt.Sprintf("Server #%d", id)
		}
		minVersion := number("versionMin", enums.ClientVersionMin)
		maxVersion := number("versionMax", enums.ClientVersionMax)
		address, ok := node.ReadString("address")
		if !ok {
			address, ok = node.ReadString("ip")
		}
		if !ok {
			missing("address")
			address = "localhost"
		}
		port := number("port", 7171)
		out.byID[id] = GameServer{
			ID: id, Name: name, Address: address, IPv4: gameServerIPv4(address),
			VersionMin: minVersion, VersionMax: maxVersion, Port: port,
		}
	}
	return out, w.list, nil
}

// Reuse the common parser to obtain DTD defaults for an empty server element.

func gameServerLocalDefaults(path string, data []byte) (*tools.XMLNode, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) {
		return gameServerPrologueReader{in}, nil
	}
	for {
		start := dec.InputOffset()
		rest := data[start:]
		if len(rest) > 1 && rest[0] == '<' && rest[1] != '!' && rest[1] != '?' {
			return &tools.XMLNode{Type: tools.ElementNode}, nil
		}
		tok, err := dec.RawToken()
		if err != nil {
			line, col := dec.InputPos()
			return nil, &tools.XMLError{Path: path, Line: line, Col: col, Msg: err.Error()}
		}
		if _, ok := tok.(xml.Directive); ok {
			prologue := bytes.Clone(data[:dec.InputOffset()])
			doc, err := tools.ParseXML(path, append(prologue, "<server/>"...))
			if err != nil {
				return nil, err
			}
			return doc.Root, nil
		}
	}
}

// Mask non-ASCII bytes in single-byte prologues to preserve RawToken offsets.

type gameServerPrologueReader struct{ io.Reader }

// Read masks high bytes in the prologue without changing token offsets.
func (r gameServerPrologueReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	for i, b := range p[:n] {
		if b >= 0x80 {
			p[i] = '_'
		}
	}
	return n, err
}

type gameServerNamespaceState uint8

const (
	gameServerNamespaceAbsent gameServerNamespaceState = iota
	gameServerNamespaceEmpty
	gameServerNamespaceBound
)

func gameServerLocalName(name string, attribute bool, scopes ...*tools.XMLNode) string {
	prefix, local, qualified := strings.Cut(name, ":")
	if !qualified || prefix == "" {
		return name
	}
	state := resolveGameServerNamespace(prefix, scopes)
	// An empty namespace binding makes attributes visible by local name.
	if state == gameServerNamespaceBound || (attribute && state == gameServerNamespaceEmpty) {
		return local
	}
	return name
}

// Resolve bindings from the element outward after consulting its DTD defaults.
func resolveGameServerNamespace(prefix string, scopes []*tools.XMLNode) gameServerNamespaceState {
	if prefix == "xml" {
		return gameServerNamespaceBound
	}
	key := "xmlns:" + prefix
	for _, scope := range scopes {
		if prefix != "xmlns" {
			for _, attr := range scope.Attrs {
				if attr.Name == key && validExplicitGameServerNamespace(attr.Value) {
					return gameServerNamespaceBound
				}
			}
		}

		// Defaults use the original QName. An empty binding blocks inheritance.
		defaults := *scope
		defaults.Attrs = nil
		if uri, present := defaults.Prop(key); present {
			if uri == "" {
				return gameServerNamespaceEmpty
			}
			return gameServerNamespaceBound
		}
	}
	return gameServerNamespaceAbsent
}

func validExplicitGameServerNamespace(uri string) bool {
	return uri != "" && uri != "http://www.w3.org/XML/1998/namespace" && uri != "http://www.w3.org/2000/xmlns/"
}

// Match inet_addr base prefixes and support a final component spanning the remaining bytes.

func gameServerIPv4(address string) [4]byte {
	invalid := [4]byte{255, 255, 255, 255}
	if end := strings.IndexAny(address, "\x00 \t\r\n\v\f"); end >= 0 {
		address = address[:end]
	}
	parts := strings.SplitN(address, ".", 5)
	if len(parts) > 4 {
		return invalid
	}
	var ip uint32
	for i, part := range parts {
		base := 10
		if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
			base, part = 16, part[2:]
		} else if strings.HasPrefix(part, "0") {
			base = 8
		}
		bits := 8
		if i == len(parts)-1 {
			bits *= 5 - len(parts)
		}
		value, err := strconv.ParseUint(part, base, bits)
		if err != nil {
			return invalid
		}
		ip = ip<<bits | uint32(value)
	}
	var result [4]byte
	binary.BigEndian.PutUint32(result[:], ip)
	return result
}
