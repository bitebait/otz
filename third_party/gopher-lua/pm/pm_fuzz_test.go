package pm

import "testing"

func TestBackreferenceRequiresClosedCapture(t *testing.T) {
	for _, pattern := range []string{"%1", "(%1)", "((a)%1)"} {
		if _, err := Find(pattern, []byte("aa"), 0, 1); err == nil || err.Error() != "invalid capture index" {
			t.Errorf("Find(%q) error = %v", pattern, err)
		}
	}
	for _, pattern := range []string{"(a)%1", "(b*)%1"} {
		if matches, err := Find(pattern, []byte("aa"), 0, 1); err != nil || len(matches) != 1 {
			t.Errorf("Find(%q) returned %d matches, error %v", pattern, len(matches), err)
		}
	}
}

func TestBackreferenceToPositionCapture(t *testing.T) {
	for _, src := range []string{"aa", ""} {
		if matches, err := Find("()%1", []byte(src), 0, 1); err != nil || len(matches) != 0 {
			t.Errorf("Find(%q, %q) returned %d matches, error %v", "()%1", src, len(matches), err)
		}
	}
}

func FuzzPMFind(f *testing.F) {
	f.Add("", "", uint8(0), int8(-1))
	f.Add("^%a+$", "letters", uint8(0), int8(1))
	f.Add("(%a+)%s+%1", "skip go go", uint8(5), int8(1))
	f.Add("%f[%a]%a+", "1abc 2def", uint8(0), int8(-1))
	f.Add("%b()", "(a(b)c)", uint8(0), int8(-1))
	f.Add("()[a-z]+", "one two", uint8(0), int8(2))
	f.Add("%z", "a\x00b", uint8(0), int8(1))
	f.Add("[abc", "abc", uint8(0), int8(1))
	f.Fuzz(func(t *testing.T, pattern, src string, start uint8, limit int8) {
		// Bound backtracking work on mutated patterns.
		if len(pattern)+len(src) > 32 {
			return
		}
		offset := int(start) % (len(src) + 2)
		matches, err := Find(pattern, []byte(src), offset, int(limit))
		if err != nil {
			if _, ok := err.(*Error); !ok {
				t.Fatalf("Find returned unexpected error type %T", err)
			}
			return
		}
		if limit > 0 && len(matches) > int(limit) {
			t.Fatalf("Find returned %d matches with limit %d", len(matches), limit)
		}
		for _, match := range matches {
			if match.CaptureLength() < 2 {
				t.Fatal("Find returned a match without its start and end")
			}
			begin, end := match.Capture(0), match.Capture(1)
			if begin < offset || end < begin || end > len(src) {
				t.Fatalf("Find returned range [%d, %d) for offset %d and source length %d", begin, end, offset, len(src))
			}
		}
	})
}
