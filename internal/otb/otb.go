// SPDX-License-Identifier: GPL-3.0-or-later

// OTB stores a four-byte version followed by an escaped node tree.

package otb

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	NodeStart  = 0xFE
	NodeEnd    = 0xFF
	EscapeChar = 0xFD
)

// Code classifies failures reading or decoding an OTB node file.
type Code int

const (
	ErrNone Code = iota
	ErrInvalidFileVersion
	ErrCanNotOpen
	ErrCanNotCreate
	ErrEOF
	ErrSeek
	ErrNotOpen
	ErrInvalidNode
	ErrInvalidFormat
	ErrTell
	ErrCouldNotWrite
	ErrCache

	ErrTooLarge
	ErrTooDeep
)

// MaxFileSize caps decompressed input to bound memory use.
const MaxFileSize = 1 << 30

const maxNodeDepth = 512

var maxFileSize int64 = MaxFileSize

var codeNames = [...]string{
	"no error", "invalid file version", "can not open file", "can not create file", "unexpected end of file",
	"seek error", "file not open", "invalid node", "invalid format", "tell error", "could not write", "cache error",
	"file too large", "node nesting too deep",
}

// String returns a diagnostic label for the failure code.
func (c Code) String() string {
	if c >= 0 && int(c) < len(codeNames) {
		return codeNames[c]
	}
	return fmt.Sprintf("error %d", int(c))
}

// Error positions are byte offsets in the decompressed file.
type Error struct {
	Code   Code
	Path   string
	Offset int64
	Err    error
}

// Error formats the failure code with the file, byte offset, and underlying error when present.
func (e *Error) Error() string {
	s := e.Code.String()
	if e.Path != "" {
		s = e.Path + ": " + s
	}
	if e.Offset >= 0 && e.Code != ErrCanNotOpen {
		s += fmt.Sprintf(" at offset 0x%X", e.Offset)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap exposes the underlying read or decode error.
func (e *Error) Unwrap() error { return e.Err }

// ReadFile falls back to path plus .gz and detects gzip by content.
func ReadFile(path string) ([]byte, error) {
	data, err := readLimited(path)
	if err != nil && !errors.Is(err, errTooLarge) {
		var gzErr error
		data, gzErr = readLimited(path + ".gz")
		if gzErr != nil && !errors.Is(gzErr, errTooLarge) {
			return nil, &Error{Code: ErrCanNotOpen, Path: path, Offset: -1, Err: err}
		}
		err = gzErr
	}
	if errors.Is(err, errTooLarge) {
		return nil, &Error{Code: ErrTooLarge, Path: path, Offset: -1, Err: fmt.Errorf("limit is %d bytes", maxFileSize)}
	}
	if len(data) >= 2 && data[0] == 0x1F && data[1] == 0x8B {
		zr, zerr := gzip.NewReader(bytes.NewReader(data))
		if zerr != nil {
			return nil, &Error{Code: ErrInvalidFormat, Path: path, Offset: 0, Err: zerr}
		}
		out, rerr := readAllLimited(zr)
		if errors.Is(rerr, errTooLarge) {
			return nil, &Error{Code: ErrTooLarge, Path: path, Offset: -1, Err: fmt.Errorf("limit is %d bytes (uncompressed)", maxFileSize)}
		}
		if rerr != nil {
			return nil, &Error{Code: ErrEOF, Path: path, Offset: int64(len(out)), Err: rerr}
		}
		return out, nil
	}
	return data, nil
}

var errTooLarge = errors.New("otb: file larger than the limit")

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() <= 0 {
		return readAllLimited(f)
	}
	if st.Size() > maxFileSize {
		return nil, errTooLarge
	}

	// Reserve one extra byte to verify EOF without reallocating.
	var buf bytes.Buffer
	buf.Grow(int(st.Size()) + bytes.MinRead)
	_, err = buf.ReadFrom(io.LimitReader(f, maxFileSize+1))
	if err == nil && int64(buf.Len()) > maxFileSize {
		return nil, errTooLarge
	}
	return buf.Bytes(), err
}

func readAllLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFileSize+1))
	if err == nil && int64(len(data)) > maxFileSize {
		return nil, errTooLarge
	}
	return data, err
}

// Reader supports concurrent read-only access.
type Reader struct {
	path    string
	data    []byte
	root    Node
	decoded []decodedNode
}

// Parse validates the whole tree before handing out any nodes.
func Parse(path string, data []byte, magic uint32) (*Reader, error) {
	if len(data) < 4 {
		return nil, &Error{Code: ErrEOF, Path: path, Offset: int64(len(data))}
	}
	version := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | uint32(data[3])<<24
	if version > magic {
		return nil, &Error{Code: ErrInvalidFileVersion, Path: path, Offset: 0}
	}
	r := &Reader{path: path, data: data}
	if len(data) < 5 || data[4] != NodeStart {
		return nil, &Error{Code: ErrInvalidFormat, Path: path, Offset: 4}
	}
	if err := validate(path, data); err != nil {
		return nil, err
	}
	n, err := r.readNode(4)
	if err != nil {
		return nil, err
	}
	r.root = n
	return r, nil
}

// A node's type byte is never escaped, even if it equals a marker.

func validate(path string, d []byte) error {
	eof := func() error { return &Error{Code: ErrEOF, Path: path, Offset: int64(len(d))} }
	pos := 5
	depth := 0
nodes:
	for pos < len(d) {
		pos++
		for {
			for pos < len(d) && d[pos] < EscapeChar {
				pos++
			}
			if pos >= len(d) {
				return eof()
			}
			marker := d[pos]
			pos++
			switch marker {
			case EscapeChar:
				pos++
			case NodeStart:
				if depth >= maxNodeDepth-1 {
					return &Error{Code: ErrTooDeep, Path: path, Offset: int64(pos - 1), Err: fmt.Errorf("limit is %d levels", maxNodeDepth)}
				}
				depth++
				continue nodes
			case NodeEnd:
				// An extra end marker after the root ends validation, matching FileLoader::openFile.

				for pos < len(d) && d[pos] == NodeEnd {
					if depth == 0 {
						return nil
					}
					depth--
					pos++
				}
				if pos == len(d) {
					if depth == 0 {
						return nil
					}
					return eof()
				}
				if d[pos] != NodeStart {
					return &Error{Code: ErrInvalidFormat, Path: path, Offset: int64(pos)}
				}
				pos++
				continue nodes
			}
		}
	}
	return eof()
}

// Load opens a node file and reads its root after checking the header.
func Load(path string, magic uint32) (*Reader, error) {
	data, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, data, magic)
}

type decodedNode struct {
	offset, first, last, next int
	kind                      byte
}

// Decode retains independent, unescaped properties and subtree boundaries.
func (r *Reader) Decode() (*Reader, error) {
	d := &Reader{path: r.path}
	if err := d.decodeNode(r.Root()); err != nil {
		return nil, err
	}
	d.root = d.decodedNode(0)
	return d, nil
}

func (r *Reader) decodeNode(n Node) error {
	index := len(r.decoded)
	first := len(r.data)
	r.data = append(r.data, n.Props()...)
	r.decoded = append(r.decoded, decodedNode{
		offset: n.Offset(), first: first, last: len(r.data), kind: n.Type(),
	})
	it := n.Children()
	for {
		child, ok, err := it.Next()
		if err != nil {
			return err
		}
		if !ok {
			r.decoded[index].next = len(r.decoded)
			return nil
		}
		if err := r.decodeNode(child); err != nil {
			return err
		}
	}
}

func (r *Reader) decodedNode(index int) Node {
	n := r.decoded[index]
	return Node{r: r, typ: n.kind, propsStart: n.offset + 2, propsEnd: index}
}

// Root returns the first node after the file header.
func (r *Reader) Root() Node { return r.root }

// Path returns the source path used in diagnostics.
func (r *Reader) Path() string { return r.path }

// Node is a view of a record in the file's node hierarchy.
type Node struct {
	r          *Reader
	typ        byte
	propsStart int
	propsEnd   int
	end        *int
}

// Type returns the tag byte stored at the start of a node.
func (n Node) Type() byte { return n.typ }

// Offset returns the file offset of the opening marker.
func (n Node) Offset() int { return n.propsStart - 2 }

// Props may alias the underlying file. Treat the result as read-only.
func (n Node) Props() []byte {
	if n.r.decoded != nil {
		d := n.r.decoded[n.propsEnd]
		return n.r.data[d.first:d.last:d.last]
	}
	raw := n.r.data[n.propsStart:n.propsEnd]
	if bytes.IndexByte(raw, EscapeChar) < 0 {
		return raw
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == EscapeChar {
			i++
			if i >= len(raw) {
				break
			}
		}
		out = append(out, raw[i])
	}
	return out
}

// PropStream opens a read cursor over the node's unescaped attributes.
func (n Node) PropStream() *PropStream { return NewPropStream(n.Props()) }

func (r *Reader) readNode(pos int) (Node, error) {
	d := r.data
	if pos+1 >= len(d) {
		return Node{}, &Error{Code: ErrEOF, Path: r.path, Offset: int64(len(d))}
	}
	n := Node{r: r, typ: d[pos+1], propsStart: pos + 2}
	i := pos + 2
	for i < len(d) {
		switch d[i] {
		case EscapeChar:
			i += 2
			continue
		case NodeStart, NodeEnd:
			if i > len(d) {
				i = len(d)
			}
			n.propsEnd = i
			return n, nil
		}
		i++
	}
	return Node{}, &Error{Code: ErrEOF, Path: r.path, Offset: int64(len(d))}
}

// Consume or skip each child before advancing its iterator.

// Children creates an iterator over the node's immediate children.
func (n Node) Children() *Children {
	c := new(Children)
	c.Reset(n)
	return c
}

// Children iterates a node's direct descendants in file order.
type Children struct {
	r         *Reader
	pos       int
	done      bool
	pending   bool
	childEnd  int
	parentEnd *int
}

// Reset reuses an iterator for the given parent's children.
func (c *Children) Reset(n Node) {
	if n.r.decoded != nil {
		*c = Children{r: n.r, pos: n.propsEnd + 1, childEnd: n.r.decoded[n.propsEnd].next}
		return
	}
	*c = Children{r: n.r, pos: n.propsEnd, parentEnd: n.end}
}

// Next advances to the next child, returning false at the end or on a read error.
func (c *Children) Next() (Node, bool, error) {
	if c.r.decoded != nil {
		if c.pos == c.childEnd {
			return Node{}, false, nil
		}
		n := c.r.decodedNode(c.pos)
		c.pos = c.r.decoded[c.pos].next
		return n, true, nil
	}
	if c.done {
		return Node{}, false, nil
	}
	d := c.r.data
	if c.pending {
		if c.childEnd == 0 {
			end, err := c.r.skipSubtree(c.pos)
			if err != nil {
				return Node{}, false, err
			}
			c.childEnd = end
		}
		c.pos = c.childEnd
		c.pending = false
		c.childEnd = 0
	}
	if c.pos >= len(d) {
		return Node{}, false, &Error{Code: ErrEOF, Path: c.r.path, Offset: int64(len(d))}
	}
	switch d[c.pos] {
	case NodeEnd:
		c.done = true
		if c.parentEnd != nil {
			*c.parentEnd = c.pos + 1
		}
		return Node{}, false, nil
	case NodeStart:
		n, err := c.r.readNode(c.pos)
		if err != nil {
			return Node{}, false, err
		}
		n.end = &c.childEnd
		c.pos = n.propsEnd
		c.pending = true
		return n, true, nil
	default:
		return Node{}, false, &Error{Code: ErrInvalidFormat, Path: c.r.path, Offset: int64(c.pos)}
	}
}

func (r *Reader) skipSubtree(pos int) (int, error) {
	d := r.data
	depth := 1
	for pos < len(d) {
		switch d[pos] {
		case EscapeChar:
			pos += 2
			continue
		case NodeStart:
			depth++
			pos += 2
			continue
		case NodeEnd:
			depth--
			pos++
			if depth == 0 {
				return pos, nil
			}
			continue
		}
		pos++
	}
	return 0, &Error{Code: ErrEOF, Path: r.path, Offset: int64(len(d))}
}

// Tree holds a decoded node and its descendants independently of a read cursor.
type Tree struct {
	Type     byte
	Props    []byte
	Children []*Tree
}

// Open reads a node file from a stream and builds its decoded tree.
func Open(r io.Reader, magic uint32) (*Tree, error) {
	data, err := readAllLimited(r)
	if errors.Is(err, errTooLarge) {
		return nil, &Error{Code: ErrTooLarge, Offset: -1, Err: fmt.Errorf("limit is %d bytes", maxFileSize)}
	}
	if err != nil {
		return nil, &Error{Code: ErrEOF, Offset: int64(len(data)), Err: err}
	}
	rd, err := Parse("", data, magic)
	if err != nil {
		return nil, err
	}
	return buildTree(rd.Root())
}

func buildTree(n Node) (*Tree, error) {
	t := &Tree{Type: n.Type(), Props: append([]byte(nil), n.Props()...)}
	it := n.Children()
	for {
		c, ok, err := it.Next()
		if err != nil {
			return nil, err
		}
		if !ok {
			return t, nil
		}
		ct, err := buildTree(c)
		if err != nil {
			return nil, err
		}
		t.Children = append(t.Children, ct)
	}
}

// ErrorCode extracts an OTB failure code from an error chain.
func ErrorCode(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ErrNone
}
