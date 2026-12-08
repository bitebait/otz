// SPDX-License-Identifier: GPL-3.0-or-later

package otb

import (
	"bytes"
	"errors"
	"testing"
)

func TestNodeNestingLimit(t *testing.T) {
	nested := func(depth int) []byte {
		data := append(make([]byte, 4), bytes.Repeat([]byte{NodeStart, 0}, depth)...)
		return append(data, bytes.Repeat([]byte{NodeEnd}, depth)...)
	}
	if _, err := Open(bytes.NewReader(nested(maxNodeDepth)), 0); err != nil {
		t.Fatal(err)
	}
	const path = "nested.otb"
	_, err := Parse(path, nested(maxNodeDepth+1), 0)
	var syntax *Error
	if !errors.As(err, &syntax) || syntax.Code != ErrTooDeep || syntax.Path != path || syntax.Offset != 4+2*maxNodeDepth {
		t.Fatalf("expected a nesting error at the first excessive node, got %v", err)
	}
}

func FuzzOTBParse(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 0, NodeStart, 0, EscapeChar})
	f.Add([]byte{0, 0, 0, 0, NodeStart, 0, NodeStart, 1, EscapeChar, NodeEnd, NodeEnd, NodeEnd})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 8<<10 {
			t.Skip()
		}
		const path = "fuzz.otb"
		r, err := Parse(path, data, 0)
		if err == nil {
			_, err = buildTree(r.Root())
		}
		if err != nil {
			var syntax *Error
			if !errors.As(err, &syntax) || syntax.Path != path || syntax.Offset < 0 || syntax.Offset > int64(len(data)) {
				t.Fatalf("expected a file offset, got %v", err)
			}
		}
	})
}
