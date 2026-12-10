// SPDX-License-Identifier: GPL-3.0-or-later

package otb

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sample() []byte {
	b := []byte{0, 0, 0, 0}
	b = append(b, NodeStart, 7, 'A', 'B', EscapeChar, NodeEnd)
	b = append(b, NodeStart, 1, EscapeChar, NodeEnd, EscapeChar, EscapeChar)
	b = append(b, NodeStart, 0xFE)
	b = append(b, NodeEnd)
	b = append(b, NodeEnd)
	b = append(b, NodeStart, 2)
	b = append(b, NodeEnd)
	b = append(b, NodeEnd)
	return b
}

func TestOpenTree(t *testing.T) {
	tr, err := Open(bytes.NewReader(sample()), 0)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Type != 7 || !bytes.Equal(tr.Props, []byte{'A', 'B', NodeEnd}) || len(tr.Children) != 2 {
		t.Fatalf("root: %+v", tr)
	}
	c1, c2 := tr.Children[0], tr.Children[1]
	if c1.Type != 1 || !bytes.Equal(c1.Props, []byte{NodeEnd, EscapeChar}) || len(c1.Children) != 1 {
		t.Fatalf("first child: %+v", c1)
	}
	if c1.Children[0].Type != 0xFE || len(c1.Children[0].Props) != 0 {
		t.Fatalf("grandchild: %+v", c1.Children[0])
	}
	if c2.Type != 2 || len(c2.Props) != 0 || len(c2.Children) != 0 {
		t.Fatalf("second child: %+v", c2)
	}
}

func TestChildrenSkipSubtree(t *testing.T) {
	r, err := Parse("x", sample(), 0)
	if err != nil {
		t.Fatal(err)
	}
	it := r.Root().Children()
	var types []byte
	for {
		n, ok, err := it.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		types = append(types, n.Type())
	}
	if !bytes.Equal(types, []byte{1, 2}) {
		t.Fatalf("types = %v", types)
	}

	it = r.Root().Children()
	n, _, _ := it.Next()
	sub := n.Children()
	g, ok, err := sub.Next()
	if err != nil || !ok || g.Type() != 0xFE {
		t.Fatalf("grandchild: %v %v %v", g, ok, err)
	}
	if _, ok, _ = sub.Next(); ok {
		t.Fatal("the grandchild should be the only one")
	}
	n2, ok, err := it.Next()
	if err != nil || !ok || n2.Type() != 2 {
		t.Fatalf("sibling: %v %v %v", n2, ok, err)
	}
	if _, ok, err = it.Next(); ok || err != nil {
		t.Fatalf("end of stream: %v %v", ok, err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		code Code
	}{
		{"short input", []byte{0, 0}, ErrEOF},
		{"version 1", []byte{1, 0, 0, 0, NodeStart, 0, NodeEnd}, ErrInvalidFileVersion},
		{"missing start marker", []byte{0, 0, 0, 0, 0x11, 0}, ErrInvalidFormat},
		{"truncated", []byte{0, 0, 0, 0, NodeStart, 1, 'x'}, ErrEOF},
	}
	for _, c := range cases {
		_, err := Open(bytes.NewReader(c.data), 0)
		if ErrorCode(err) != c.code {
			t.Errorf("%s: %v (code %v), expected %v", c.name, err, ErrorCode(err), c.code)
		}
	}

	bad := []byte{0, 0, 0, 0, NodeStart, 1, NodeStart, 2, NodeEnd, 0x55, NodeEnd}
	_, err := Open(bytes.NewReader(bad), 0)
	var e *Error
	if !errors.As(err, &e) || e.Code != ErrInvalidFormat || e.Offset != 9 {
		t.Errorf("stray byte: %v", err)
	}
}

func TestReadFileGzipAndFallback(t *testing.T) {
	dir := t.TempDir()
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	zw.Write(sample())
	zw.Close()
	if err := os.WriteFile(filepath.Join(dir, "a.otb"), zb.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.otb.gz"), zb.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.otb", "b.otb"} {
		r, err := Load(filepath.Join(dir, name), 0)
		if err != nil || r.Root().Type() != 7 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Load(filepath.Join(dir, "c.otb"), 0); ErrorCode(err) != ErrCanNotOpen {
		t.Errorf("missing: %v", err)
	}
}

func TestPropStreamRoundTrip(t *testing.T) {
	var w PropWriteStream
	w.AddByte(0xAB)
	w.AddShort(0xBEEF)
	w.AddLong(0xDEADBEEF)
	w.AddTime(-5)
	w.AddFloat(1.5)
	w.AddString("héllo")
	w.AddLongString("long")
	w.AddByte(9)

	p := NewPropStream(w.Bytes())
	if v, ok := p.Byte(); !ok || v != 0xAB {
		t.Fatal("byte")
	}
	if v, ok := p.Short(); !ok || v != 0xBEEF {
		t.Fatal("short")
	}
	if v, ok := p.Long(); !ok || v != 0xDEADBEEF {
		t.Fatal("long")
	}
	if v, ok := p.Time(); !ok || v != -5 {
		t.Fatal("time")
	}
	if v, ok := p.Float(); !ok || v != 1.5 {
		t.Fatal("float")
	}
	if v, ok := p.String(); !ok || v != "héllo" {
		t.Fatalf("string %q", v)
	}
	if v, ok := p.LongString(); !ok || v != "long" {
		t.Fatalf("longstring %q", v)
	}
	if !p.Skip(1) || p.Size() != 0 {
		t.Fatal("skip")
	}

	q := NewPropStream([]byte{1, 2, 3})
	if _, ok := q.Long(); ok || q.Size() != 3 {
		t.Fatal("short long")
	}
	if _, ok := NewPropStream([]byte{5, 0, 'a'}).String(); ok {
		t.Fatal("short string")
	}
}

const refRoot = "../../reference/3777"

func requireReference(t testing.TB) {
	t.Helper()
	if _, err := os.Stat(refRoot); os.IsNotExist(err) {
		t.Skip("reference/3777 is required for the original OTB and OTBM fixtures")
	} else if err != nil {
		t.Fatal(err)
	}
}

func TestRealItemsOTB(t *testing.T) {
	requireReference(t)
	path := refRoot + "/data/items/items.otb"
	r, err := Load(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	it := r.Root().Children()
	flat := 0
	for {
		_, ok, err := it.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		flat++
	}
	data, _ := os.ReadFile(path)
	tr, err := Open(bytes.NewReader(data), 0)
	if err != nil {
		t.Fatal(err)
	}
	if flat == 0 || flat != len(tr.Children) {
		t.Fatalf("children: iterator %d, tree %d", flat, len(tr.Children))
	}
	t.Logf("items.otb: %d nodes of item", flat)
}

type refStream struct {
	d   []byte
	pos int
}

func (s *refStream) readByte() (byte, bool) {
	if s.pos >= len(s.d) {
		return 0, false
	}
	b := s.d[s.pos]
	s.pos++
	return b, true
}

func (s *refStream) parseNode() (bool, Code) {
	for {
		if _, ok := s.readByte(); !ok {
			return false, ErrEOF
		}
		for {
			b, ok := s.readByte()
			if !ok {
				return false, ErrEOF
			}
			skipNode := false
			switch b {
			case NodeStart:
				if ok, c := s.parseNode(); !ok {
					return false, c
				}
			case NodeEnd:
				b2, ok := s.readByte()
				if !ok {
					return true, ErrNone
				}
				switch b2 {
				case NodeStart:
					skipNode = true
				case NodeEnd:
					s.pos--
					return true, ErrNone
				default:
					return false, ErrInvalidFormat
				}
			case EscapeChar:
				if _, ok := s.readByte(); !ok {
					return false, ErrEOF
				}
			}
			if skipNode {
				break
			}
		}
	}
}

func TestValidateMatchesParseNode(t *testing.T) {
	check := func(body []byte) {
		data := append([]byte{0, 0, 0, 0, NodeStart}, body...)
		ref := refStream{d: data, pos: 5}
		want, wantCode := ref.parseNode()
		_, err := Parse("probe.otb", data, 0)
		if want != (err == nil) {
			t.Fatalf("% X: accepted original=%v (%v), Go error=%v", data, want, wantCode, err)
		}
		if !want {
			offset := ref.pos
			if wantCode == ErrInvalidFormat {
				offset--
			}
			var e *Error
			if !errors.As(err, &e) || e.Code != wantCode || e.Offset != int64(offset) || e.Path != "probe.otb" {
				t.Fatalf("% X: error %v, expected %v at byte %d of probe.otb", data, err, wantCode, offset)
			}
		}
	}
	alphabet := []byte{NodeStart, NodeEnd, EscapeChar, 0x01, 0x02}
	var gen func(prefix []byte, n int)
	gen = func(prefix []byte, n int) {
		check(prefix)
		if n == 0 {
			return
		}
		for _, b := range alphabet {
			gen(append(prefix[:len(prefix):len(prefix)], b), n-1)
		}
	}
	gen(nil, 7)
	rng := rand.New(rand.NewSource(3777))
	for i := 0; i < 30000; i++ {
		n := 8 + rng.Intn(14)
		body := make([]byte, n)
		for j := range body {
			body[j] = alphabet[rng.Intn(len(alphabet))]
		}
		check(body)
	}
}

func TestValidateRootTail(t *testing.T) {
	head := []byte{0, 0, 0, 0, NodeStart, 7, 'A'}
	cases := []struct {
		name string
		tail []byte
		ok   bool
	}{
		{"end of file", []byte{NodeEnd}, true},
		{"extra NODE_END", []byte{NodeEnd, NodeEnd, 'x', 'y'}, true},
		{"root sibling", []byte{NodeEnd, NodeStart, 8, NodeEnd}, true},
		{"truncated root sibling", []byte{NodeEnd, NodeStart, 8}, false},
		{"trailing garbage after root", []byte{NodeEnd, 0x55}, false},
		{"escape byte after root", []byte{NodeEnd, EscapeChar, NodeEnd}, false},
		{"unclosed root", nil, false},
	}
	for _, c := range cases {
		data := append(append([]byte(nil), head...), c.tail...)
		_, err := Open(bytes.NewReader(data), 0)
		if (err == nil) != c.ok {
			t.Errorf("%s: error = %v, expected ok=%v", c.name, err, c.ok)
		}
	}
	_, err := Open(bytes.NewReader(append(append([]byte(nil), head...), NodeEnd, 0x55)), 0)
	var e *Error
	if !errors.As(err, &e) || e.Code != ErrInvalidFormat || e.Offset != 8 {
		t.Errorf("trailing garbage after root: %v", err)
	}

	if _, err := Parse("x.otb", append(append([]byte(nil), head...), NodeEnd, 0x55), 0); ErrorCode(err) != ErrInvalidFormat {
		t.Errorf("Parse with trailing garbage: %v", err)
	}
}

func TestReadFileSizeLimit(t *testing.T) {
	old := maxFileSize
	maxFileSize = 256
	t.Cleanup(func() { maxFileSize = old })
	dir := t.TempDir()
	gz := func(b []byte) []byte {
		var zb bytes.Buffer
		zw := gzip.NewWriter(&zb)
		zw.Write(b)
		zw.Close()
		return zb.Bytes()
	}
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bomb := write("bomb.otb", gz(make([]byte, 100000)))
	if _, err := ReadFile(bomb); ErrorCode(err) != ErrTooLarge {
		t.Errorf("gzip that expands extra: %v", err)
	}
	big := write("big.otb", make([]byte, 300))
	if _, err := ReadFile(big); ErrorCode(err) != ErrTooLarge {
		t.Errorf("large file: %v", err)
	}
	if _, err := ReadFile(write("viagz.otb", nil)); err != nil {
		t.Errorf("empty: %v", err)
	}

	write("g.otb.gz", gz(make([]byte, 100000)))
	if _, err := ReadFile(filepath.Join(dir, "g.otb")); ErrorCode(err) != ErrTooLarge {
		t.Errorf("fallback .gz: %v", err)
	}
	if _, err := Open(bytes.NewReader(make([]byte, 300)), 0); ErrorCode(err) != ErrTooLarge {
		t.Errorf("Open: %v", err)
	}
	ok := write("ok.otb", gz(sample()[:min(len(sample()), 200)]))
	if _, err := ReadFile(ok); err != nil {
		t.Errorf("short gzip input: %v", err)
	}
	if got := ErrTooLarge.String(); got != "file too large" {
		t.Errorf("name = %q", got)
	}
}

func TestPropStreamStringFailureConsumesLength(t *testing.T) {
	ps := NewPropStream([]byte{5, 0, 'a', 'b', 'c'})
	if _, ok := ps.String(); ok || ps.Size() != 3 {
		t.Errorf("Short string: ok=%v, remain %d (expected 3)", ok, ps.Size())
	}
	ps = NewPropStream([]byte{9, 0, 0, 0, 'x'})
	if _, ok := ps.LongString(); ok || ps.Size() != 1 {
		t.Errorf("Short LongString: ok=%v, remain %d (expected 1)", ok, ps.Size())
	}
	ps = NewPropStream([]byte{7})
	if _, ok := ps.String(); ok || ps.Size() != 1 {
		t.Errorf("String without size: remain %d", ps.Size())
	}
	ps = NewPropStream([]byte{2, 0, 'h', 'i', 'z'})
	if s, ok := ps.String(); !ok || s != "hi" || ps.Size() != 1 {
		t.Errorf("valid String: %q %v %d", s, ok, ps.Size())
	}
	ps = NewPropStream([]byte{0xFF, 0xFF, 0xFF, 0xFF, 'x'})
	if _, ok := ps.LongString(); ok || ps.Size() != 1 {
		t.Errorf("oversized LongString: ok=%v, %d bytes left", ok, ps.Size())
	}
}

func BenchmarkParseRealMap(b *testing.B) {
	requireReference(b)
	data, err := ReadFile(refRoot + "/data/world/forgotten.otbm")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse("forgotten.otbm", data, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzOTBDecodedTree(f *testing.F) {
	f.Add(sample())
	f.Add([]byte{0, 0, 0, 0, NodeStart, 0, NodeEnd})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 2048 {
			t.Skip()
		}
		raw, err := Parse("tree.otb", data, 0)
		if err != nil {
			return
		}
		decoded, err := raw.Decode()
		if err != nil || decoded.Path() != raw.Path() {
			t.Fatalf("Decode changed the input path or failed: %v", err)
		}
		compareFuzzOTBNodes(t, raw.Root(), decoded.Root())
	})
}

func compareFuzzOTBNodes(t *testing.T, raw, decoded Node) {
	t.Helper()
	if raw.Type() != decoded.Type() || raw.Offset() != decoded.Offset() || !bytes.Equal(raw.Props(), decoded.Props()) {
		t.Fatalf("decoded node differs at offset %d", raw.Offset())
	}
	a, b := raw.Children(), decoded.Children()
	for {
		left, more, err := a.Next()
		right, decodedMore, decodedErr := b.Next()
		if err != nil || decodedErr != nil || more != decodedMore {
			t.Fatalf("child iteration differs at offset %d: %v, %v", raw.Offset(), err, decodedErr)
		}
		if !more {
			return
		}
		compareFuzzOTBNodes(t, left, right)
	}
}

type fuzzOTBChunkReader struct {
	io.Reader
	size int
}

func (r fuzzOTBChunkReader) Read(p []byte) (int, error) {
	return r.Reader.Read(p[:min(len(p), r.size)])
}

type fuzzOTBErrorReader struct{ err error }

func (r fuzzOTBErrorReader) Read([]byte) (int, error) { return 0, r.err }

func FuzzOTBOpenReader(f *testing.F) {
	f.Add(sample(), uint8(1), uint32(0))
	f.Add(sample()[:8], uint8(4), uint32(0))
	f.Add([]byte{1, 0, 0, 0, NodeStart, 0, NodeEnd}, uint8(5), uint32(0))
	f.Fuzz(func(t *testing.T, data []byte, size uint8, magic uint32) {
		if len(data) > 2048 {
			t.Skip()
		}
		parsed, wantErr := Parse("", data, magic)
		var want *Tree
		if wantErr == nil {
			want, wantErr = buildTree(parsed.Root())
		}
		for _, reader := range []io.Reader{bytes.NewReader(data), fuzzOTBChunkReader{bytes.NewReader(data), int(size) + 1}} {
			got, err := Open(reader, magic)
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(err, wantErr) {
				t.Fatalf("Open differs from Parse: %v, want %v", err, wantErr)
			}
		}
		failure := errors.New("reader failed")
		_, err := Open(io.MultiReader(bytes.NewReader(data), fuzzOTBErrorReader{failure}), magic)
		var diag *Error
		if !errors.Is(err, failure) || !errors.As(err, &diag) || diag.Code != ErrEOF || diag.Offset != int64(len(data)) {
			t.Fatalf("unexpected read diagnostic: %v", err)
		}
	})
}

func FuzzOTBFileCompression(f *testing.F) {
	f.Add(sample(), uint16(2))
	f.Add(sample(), uint16(30))
	f.Add([]byte{}, uint16(0))
	f.Fuzz(func(t *testing.T, payload []byte, cut uint16) {
		if len(payload) > 2048 {
			t.Skip()
		}
		data := append([]byte{0, 0, 0, 0}, payload...)
		path := filepath.Join(t.TempDir(), "data.otb")
		write := func(name string, b []byte) {
			t.Helper()
			if err := os.WriteFile(name, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		check := func(name string) {
			t.Helper()
			got, err := ReadFile(name)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("ReadFile(%s) changed the data: %v", name, err)
			}
		}
		write(path, data)
		check(path)

		var compressed bytes.Buffer
		zw := gzip.NewWriter(&compressed)
		if _, err := zw.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		write(path, compressed.Bytes())
		check(path)
		fallback := path + ".fallback"
		write(fallback+".gz", compressed.Bytes())
		check(fallback)

		for _, n := range []int{2 + int(cut)%(compressed.Len()-2), compressed.Len() - 1} {
			write(path, compressed.Bytes()[:n])
			_, err := ReadFile(path)
			wantCode := ErrEOF
			if n < 10 {
				wantCode = ErrInvalidFormat
			}
			var diag *Error
			if !errors.As(err, &diag) || diag.Path != path || diag.Code != wantCode {
				t.Fatalf("unexpected diagnostic at gzip length %d: %v", n, err)
			}
		}
	})
}
