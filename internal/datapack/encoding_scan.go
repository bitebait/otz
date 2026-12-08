// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bitebait/otz/internal/tools"
)

const (
	maxEncodingFindingsPerFile = 5
	maxEncodingTotalFindings   = 50
	maxEncodingFileBytes       = 16 << 20
	maxEncodingTotalBytes      = 64 << 20
	maxEncodingFiles           = 10000
)

// EncodingFindingKind describes why a character may be displayed incorrectly.
type EncodingFindingKind uint8

const (
	// EncodingLuaUTF8Latin1 identifies a UTF-8 Lua character representable in Latin-1.
	EncodingLuaUTF8Latin1 EncodingFindingKind = iota
	// EncodingLuaUTF8NonLatin1 identifies a Lua character outside Latin-1.
	EncodingLuaUTF8NonLatin1
	// EncodingXMLNonLatin1 identifies an XML character outside Latin-1.
	EncodingXMLNonLatin1
)

// EncodingFinding identifies the first character of interest on a source line.
type EncodingFinding struct {
	File        string
	Line        int
	Rune        rune
	Kind        EncodingFindingKind
	HasFallback bool
}

// EncodingScanResult contains the findings and the omissions due to scan limits.
type EncodingScanResult struct {
	Findings     []EncodingFinding
	Omitted      int
	SkippedFiles []string
}

// ScanEncoding checks Lua strings and XML characters without executing Lua.
// An empty path skips that input. Read errors can accompany partial results.
func ScanEncoding(configFile, dataDir, modsDir string) (EncodingScanResult, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return EncodingScanResult{}, err
	}
	scan := encodingScan{
		cwd:       cwd,
		seen:      make(map[string]struct{}),
		bytesLeft: maxEncodingTotalBytes,
	}
	if configFile != "" {
		scan.record(scan.file(configFile, true))
	}
	for _, root := range []string{dataDir, modsDir} {
		if root == "" || scan.fileLimitReached {
			continue
		}
		scan.record(fs.WalkDir(os.DirFS(root), ".", func(rel string, entry fs.DirEntry, err error) error {
			path := filepath.Join(root, filepath.FromSlash(rel))
			if err != nil {
				scan.record(fmt.Errorf("%s: %w", path, err))
				return nil
			}
			if rel == "." && !entry.IsDir() {
				return fmt.Errorf("%s: not a directory", path)
			}
			if !entry.Type().IsRegular() && entry.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			switch strings.ToLower(filepath.Ext(entry.Name())) {
			case ".lua":
				scan.record(scan.file(path, true))
			case ".xml":
				scan.record(scan.file(path, false))
			}
			if scan.fileLimitReached {
				return fs.SkipAll
			}
			return nil
		}))
	}
	slices.SortFunc(scan.result.Findings, func(a, b EncodingFinding) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Rune, b.Rune))
	})
	slices.Sort(scan.result.SkippedFiles)
	return scan.result, scan.firstErr
}

type encodingScan struct {
	result           EncodingScanResult
	firstErr         error
	cwd              string
	seen             map[string]struct{}
	bytesLeft        int
	fileLimitReached bool
}

func (s *encodingScan) record(err error) {
	if s.firstErr == nil && err != nil {
		s.firstErr = err
	}
}

func (s *encodingScan) file(path string, luaSource bool) error {
	abs := path
	if !filepath.IsAbs(path) {
		abs = filepath.Join(s.cwd, path)
	}
	rel, err := filepath.Rel(s.cwd, abs)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	name := filepath.ToSlash(rel)
	if _, exists := s.seen[name]; exists {
		return nil
	}
	if len(s.seen) == maxEncodingFiles {
		s.result.SkippedFiles = append(s.result.SkippedFiles, name)
		s.fileLimitReached = true
		return nil
	}
	s.seen[name] = struct{}{}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}

	limit := min(maxEncodingFileBytes, s.bytesLeft)
	if info.Size() > int64(limit) {
		s.result.SkippedFiles = append(s.result.SkippedFiles, name)
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	s.bytesLeft = max(0, s.bytesLeft-len(data))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(data) > limit {
		s.result.SkippedFiles = append(s.result.SkippedFiles, name)
		return nil
	}
	s.find(name, bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), luaSource)
	return nil
}

func (s *encodingScan) find(file string, data []byte, luaSource bool) {
	var scanLine func([]byte) rune
	if luaSource {
		scanLine = (&luaEncodingLexer{}).line
	} else {
		scanLine = (&xmlEncodingLexer{decode: xmlEncodingDecoder(data)}).line
	}
	count := 0
	for line := 1; len(data) > 0; line++ {
		body, rest := encodingLine(data, luaSource)
		data = rest
		r := scanLine(body)
		if r == 0 {
			continue
		}
		s.add(file, line, r, luaSource)
		count++
		if count == maxEncodingFindingsPerFile {
			return
		}
	}
}

func (s *encodingScan) add(file string, line int, r rune, luaSource bool) {
	if len(s.result.Findings) == maxEncodingTotalFindings {
		s.result.Omitted++
		return
	}
	finding := EncodingFinding{File: file, Line: line, Rune: r, Kind: EncodingXMLNonLatin1}
	if luaSource {
		if r <= 0xFF {
			finding.Kind = EncodingLuaUTF8Latin1
		} else {
			finding.Kind = EncodingLuaUTF8NonLatin1
			_, finding.HasFallback = tools.ClientLatin1Fallback(r)
		}
	}
	s.result.Findings = append(s.result.Findings, finding)
}

func encodingLine(data []byte, luaSource bool) ([]byte, []byte) {
	i := bytes.IndexAny(data, "\r\n")
	if i < 0 {
		return data, nil
	}
	end := i + 1
	if end < len(data) && (data[i] == '\r' && data[end] == '\n' ||
		luaSource && data[i] == '\n' && data[end] == '\r') {
		end++
	}
	return data[:i], data[end:]
}

type luaEncodingLexer struct {
	quote    byte
	longSize int
	comment  bool
}

func (l *luaEncodingLexer) line(data []byte) rune {
	var found rune
	for len(data) > 0 {
		c := data[0]
		switch {
		case l.longSize != 0:
			if c == ']' && luaBracketSize(data, ']') == l.longSize {
				data = data[l.longSize:]
				l.longSize = 0
				l.comment = false
				continue
			}
		case l.quote != 0:
			switch c {
			case l.quote:
				l.quote = 0
			case '\\':
				data = data[1:]
				if len(data) == 0 {
					return found
				}
				c = data[0]
			}
		default:
			data = l.open(data)
			continue
		}
		if c < utf8.RuneSelf || l.comment || found != 0 {
			data = data[1:]
			continue
		}
		r, size := utf8.DecodeRune(data)
		if r != utf8.RuneError {
			found = r
		}
		data = data[size:]
	}
	l.quote = 0
	return found
}

func (l *luaEncodingLexer) open(data []byte) []byte {
	if data[0] == '"' || data[0] == '\'' {
		l.quote = data[0]
		return data[1:]
	}
	if bytes.HasPrefix(data, []byte("--")) {
		data = data[2:]
		l.longSize = luaBracketSize(data, '[')
		if l.longSize == 0 {
			return nil
		}
		l.comment = true
		return data[l.longSize:]
	}
	if l.longSize = luaBracketSize(data, '['); l.longSize != 0 {
		return data[l.longSize:]
	}
	return data[1:]
}

func luaBracketSize(data []byte, bracket byte) int {
	if len(data) == 0 || data[0] != bracket {
		return 0
	}
	i := 1
	for i < len(data) && data[i] == '=' {
		i++
	}
	if i < len(data) && data[i] == bracket {
		return i + 1
	}
	return 0
}

type xmlEncodingLexer struct {
	decode  func(byte) rune
	comment bool
	cdata   bool
}

func xmlEncodingDecoder(data []byte) func(byte) rune {
	const prefix = "<?xml"
	if !bytes.HasPrefix(data, []byte(prefix)) || len(data) == len(prefix) ||
		!strings.ContainsRune(" \t\r\n", rune(data[len(prefix)])) {
		return nil
	}
	attrs, _, ok := bytes.Cut(data[len(prefix):], []byte("?>"))
	if !ok {
		return nil
	}
	var declaration struct {
		Encoding string `xml:"encoding,attr"`
	}
	tag := append(append([]byte("<xml"), attrs...), '/', '>')
	if err := xml.Unmarshal(tag, &declaration); err != nil {
		return nil
	}
	return tools.XMLSingleByteDecoder(declaration.Encoding)
}

func (x *xmlEncodingLexer) line(data []byte) rune {
	var found rune
	for len(data) > 0 {
		switch {
		case x.comment:
			i := bytes.Index(data, []byte("-->"))
			if i < 0 {
				return found
			}
			x.comment = false
			data = data[i+3:]
			continue
		case x.cdata && bytes.HasPrefix(data, []byte("]]>")):
			x.cdata = false
			data = data[3:]
			continue
		case !x.cdata && bytes.HasPrefix(data, []byte("<!--")):
			x.comment = true
			data = data[4:]
			continue
		case !x.cdata && bytes.HasPrefix(data, []byte("<![CDATA[")):
			x.cdata = true
			data = data[9:]
			continue
		}
		if found == 0 {
			r, size := x.character(data)
			if r > 0xFF {
				found = r
			}
			data = data[size:]
		} else {
			data = data[1:]
		}
	}
	return found
}

func (x *xmlEncodingLexer) character(data []byte) (rune, int) {
	if !x.cdata && bytes.HasPrefix(data, []byte("&#")) {
		if r, size := xmlNumericReference(data); size != 0 {
			return r, size
		}
	}
	if data[0] < utf8.RuneSelf {
		return rune(data[0]), 1
	}
	if x.decode != nil {
		return x.decode(data[0]), 1
	}
	r, size := utf8.DecodeRune(data)
	if size == 1 {
		return 0, 1
	}
	return r, size
}

func xmlNumericReference(data []byte) (rune, int) {
	start, base := 2, rune(10)
	if start < len(data) && data[start] == 'x' {
		start++
		base = 16
	}
	var r rune
	for i := start; i < len(data); i++ {
		if data[i] == ';' && i > start && utf8.ValidRune(r) {
			return r, i + 1
		}
		c := rune(data[i])
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case base == 16 && 'a' <= c && c <= 'f':
			c = c - 'a' + 10
		case base == 16 && 'A' <= c && c <= 'F':
			c = c - 'A' + 10
		default:
			return 0, 0
		}
		r = r*base + c
		if r > utf8.MaxRune {
			break
		}
	}
	return 0, 0
}
