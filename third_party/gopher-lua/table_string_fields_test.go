package lua

import (
	"math"
	"strconv"
	"testing"
)

type tableFieldExternal []byte

func (v tableFieldExternal) String() string   { return string(v) }
func (v tableFieldExternal) Type() LValueType { return LTString }

func TestTableStringFieldStorage(t *testing.T) {
	state := NewState()
	defer state.Close()
	table := newLTable(0, 4)
	var typedNil *LUserData
	values := []struct {
		name  string
		key   string
		value LValue
		kind  stringFieldKind
	}{
		{"empty key and text", "", LString(""), stringFieldText},
		{"false under a numeric string key", "1", LFalse, stringFieldFalse},
		{"true boolean", "true", LTrue, stringFieldTrue},
		{"binary key and text", "binary\x00\xff", LString("\x00\xff"), stringFieldText},
		{"positive zero", "zero", LNumber(0), stringFieldNumber},
		{"negative zero", "negative zero", LNumber(math.Copysign(0, -1)), stringFieldNumber},
		{"positive infinity", "infinity", LNumber(math.Inf(1)), stringFieldNumber},
		{"NaN with payload", "nan", LNumber(math.Float64frombits(0x7ff8000000000042)), stringFieldNumber},
		{"Go nil interface", "Go nil", nil, stringFieldReference},
		{"typed nil userdata", "typed nil", typedNil, stringFieldReference},
		{"self reference", "self", table, stringFieldReference},
		{"function reference", "function", state.NewFunction(func(*LState) int { return 0 }), stringFieldReference},
		{"userdata reference", "userdata", state.NewUserData(), stringFieldReference},
		{"thread reference", "thread", state, stringFieldReference},
		{"channel reference", "channel", make(LChannel), stringFieldReference},
		{"external slice identity", "external", tableFieldExternal{0, 255}, stringFieldReference},
	}
	checkValue := func(t *testing.T, key string, got, want LValue) {
		t.Helper()
		switch want := want.(type) {
		case LNumber:
			n, ok := got.(LNumber)
			if !ok || math.Float64bits(float64(n)) != math.Float64bits(float64(want)) {
				t.Fatalf("%q returned %v, want number bits %x", key, got, math.Float64bits(float64(want)))
			}
		case tableFieldExternal:
			v, ok := got.(tableFieldExternal)
			if !ok || len(v) != len(want) || &v[0] != &want[0] {
				t.Fatalf("%q lost its external value: %v", key, got)
			}
		default:
			if got != want {
				t.Fatalf("%q returned %v, want %v", key, got, want)
			}
		}
	}

	for _, v := range values {
		table.RawSetString(v.key, v.value)
		t.Run(v.name, func(t *testing.T) {
			small := newLTable(0, 4)
			small.RawSetString(v.key, v.value)
			if !small.hasStringField(v.key) || small.smallStrings.kinds[0] != v.kind {
				t.Fatalf("%q did not occupy a small slot of kind %v", v.key, v.kind)
			}
			checkValue(t, v.key, small.RawGetString(v.key), v.value)
			small.RawSetStringBool(v.key, LFalse)
			if fields := small.smallStrings; fields.texts[0] != "" || fields.numbers[0] != 0 || fields.boxed[0] != nil {
				t.Fatalf("%q retained a previous value after overwrite", v.key)
			}
			checkValue(t, v.key, table.RawGetString(v.key), v.value)
			checkValue(t, v.key, table.RawGet(LString(v.key)), v.value)
			checkValue(t, v.key, table.RawGetH(LString(v.key)), v.value)
		})
	}
	if table.smallStrings != nil || len(table.strdict) != len(values) {
		t.Fatalf("large representation has %d entries, want %d", len(table.strdict), len(values))
	}

	var key LValue = LNil
	seen := make(map[LValue]LValue)
	table.ForEach(func(k, v LValue) {
		if _, ok := seen[k]; ok {
			t.Fatalf("ForEach repeated %v", k)
		}
		seen[k] = v
	})
	if len(seen) != len(values) {
		t.Fatalf("ForEach visited %d entries, want %d", len(seen), len(values))
	}
	for _, v := range values {
		var got LValue
		key, got = table.Next(key)
		if key != LString(v.key) {
			t.Fatalf("Next returned key %v, want %q", key, v.key)
		}
		checkValue(t, v.key, got, v.value)
		checkValue(t, v.key, seen[key], v.value)
	}
	if key, value := table.Next(key); key != LNil || value != LNil {
		t.Fatalf("Next returned an extra entry: %v = %v", key, value)
	}

	for _, v := range values {
		table.RawSetString(v.key, LFalse)
		if field := table.strdict[v.key]; field != LFalse {
			t.Fatalf("%q retained data after overwrite: %+v", v.key, field)
		}
	}
	table.RawSetString("self", table)
	table.RawSetString("self", LNil)
	if table.hasStringField("self") || table.RawGetString("self") != LNil {
		t.Fatal("deleting a reference retained its value")
	}
}

func TestTableStringFieldsThroughVM(t *testing.T) {
	state := NewState()
	defer state.Close()
	if err := state.DoString(`
		local t = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17}
		local ref, reads, writes = {}, 0, 0
		local relay = setmetatable({}, {
			__index = function(self, k)
				reads = reads + 1
				return ref
			end,
			__newindex = function(self, k, v)
				writes = writes + 1
				rawset(t, k, v)
			end
		})
		setmetatable(t, {__index = relay, __newindex = relay})
		t.flag = ref
		t.other = "text"
		t.flag = nil
		t.flag = false
		assert(t.flag == false and reads == 0 and writes == 3)
		t.flag = true
		local dynamic = string.sub("_flag", 2)
		t[dynamic] = false
		assert(t.flag == false and writes == 3)
		assert(t.missing == ref and reads == 1 and rawget(t, "missing") == nil)
		assert(next(t, "flag") == "other")
		t.flag = nil
		t.flag = ref
		assert(next(t, "flag") == "other" and t.flag == ref and writes == 4)
		rawset(t, "1", "string key")
		assert(t[1] == 1 and t["1"] == "string key")
		t[18] = nil
		assert(table.remove(t) == 17 and #t == 16)
		assert(not pcall(rawset, t, nil, true))
		assert(not pcall(rawset, t, 0/0, true))
		for indexed = 0, 1 do
			local a = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17}
			a["1"] = false
			a.second = ""
			if indexed == 1 then assert(next(a, "1") == "second") end
			a.third, a.fourth, a.fifth, a.sixth = true, true, true, true
			if indexed == 0 then assert(next(a, "1") == "second") end
			a[18] = nil
			assert(a[1] == 1 and a["1"] == false and a.second == "")
			assert(table.remove(a) == 17 and #a == 16)
		end
	`); err != nil {
		t.Fatal(err)
	}
}

func TestTableStringFieldsAcrossCompaction(t *testing.T) {
	for _, tc := range []struct {
		name    string
		indexed bool
	}{
		{name: "cursor index created after compaction"},
		{name: "cursor index created before compaction", indexed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := newLTable(0, 4)
			table.RawSetString("first", LFalse)
			table.RawSetString("second", nil)
			table.RawSetString("discarded", table)
			table.RawSetString("discarded", LNil)
			if tc.indexed {
				table.Next(LString("first"))
			}
			for i := 1; i <= defaultHashCap+2; i++ {
				if i%2 == 0 {
					key := strconv.Itoa(i)
					table.RawSetString(key, LTrue)
					table.RawSetString(key, LNil)
				} else {
					key := LNumber(-i)
					table.RawSetH(key, LTrue)
					table.RawSetH(key, LNil)
				}
			}
			if len(table.keys) != defaultHashCap+5 {
				t.Fatalf("before compacting, retained %d slots", len(table.keys))
			}
			table.RawSetString("last", LNumber(0))
			if len(table.keys) != 3 || table.deletedStringKeys != nil || table.deletedHashKeys != nil {
				t.Fatalf("compaction retained old history: %v", table.keys)
			}
			if table.stringFieldCount() != 3 || table.hasStringField("discarded") {
				t.Fatal("compaction retained a deleted value")
			}
			key, value := table.Next(LString("discarded"))
			if key != LString("second") || value != nil {
				t.Fatalf("resuming reclaimed cursor returned %v = %v, want second = Go nil", key, value)
			}
		})
	}
}

func TestTableStringFieldPromotion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		indexed bool
	}{
		{name: "cursor index created after promotion"},
		{name: "cursor index created before promotion", indexed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := newLTable(0, 4)
			table.RawSetString("removed", table)
			number := LNumber(math.Float64frombits(0x7ff8000000000042))
			table.RawSetStringNumber("number", number)
			table.RawSetStringText("text", "old\x00\xff")
			table.RawSetStringBool("bool", LFalse)
			table.RawSetString("nil", nil)
			if table.stringFieldCount() != 5 || table.strdict != nil {
				t.Fatal("five live fields must stay in the block")
			}
			if tc.indexed {
				table.Next(LString("removed"))
			}
			table.RawSetString("removed", LNil)
			if fields := table.smallStrings; fields.keys[4] != "" || fields.boxed[4] != nil || fields.texts[4] != "" {
				t.Fatal("removal retained the old last slot")
			}
			capturedNumber := table.RawGetString("number")
			table.RawSetStringBool("extra", LTrue)
			table.RawSetStringBool("sixth", LTrue)
			if table.smallStrings != nil || len(table.strdict) != 6 || (table.k2i != nil) != tc.indexed {
				t.Fatal("promotion changed the cursor index or lost a live field")
			}
			if _, ok := table.strdict["number"].(LNumber); !ok {
				t.Fatal("promotion failed to reuse the materialized number")
			}
			if field, ok := table.strdict["text"].(*textStringField); !ok || field.boxed != nil {
				t.Fatal("promotion materialized an unread text")
			}
			key, value := table.Next(LString("removed"))
			if key != LString("number") || math.Float64bits(float64(value.(LNumber))) != math.Float64bits(float64(number)) {
				t.Fatalf("old cursor returned %v = %v", key, value)
			}
			key, capturedText := table.Next(key)
			if key != LString("text") || capturedText != LString("old\x00\xff") {
				t.Fatalf("number cursor returned %v = %v", key, capturedText)
			}
			var capturedBool LValue
			table.ForEach(func(k, v LValue) {
				if k == LString("bool") {
					capturedBool = v
				}
			})
			table.RawSetStringNumber("number", LNumber(math.Copysign(0, -1)))
			table.RawSetStringText("text", "")
			table.RawSetStringBool("bool", LTrue)
			table.RawSetString("nil", LNil)
			if math.Float64bits(float64(capturedNumber.(LNumber))) != math.Float64bits(float64(number)) || capturedText != LString("old\x00\xff") || capturedBool != LFalse {
				t.Fatal("a captured value changed after rewriting its field")
			}
			if got := table.RawGetString("number"); !math.Signbit(float64(got.(LNumber))) || table.RawGetString("text") != LString("") || table.hasStringField("nil") {
				t.Fatal("replacement lost signed zero, empty text or removal")
			}
		})
	}
}

func TestTableStringFieldForEachMutation(t *testing.T) {
	table := newLTable(0, 4)
	for _, key := range []string{"first", "removed", "third", "fourth", "fifth"} {
		table.RawSetStringText(key, LString(key))
	}
	seen := make(map[LValue]LValue)
	table.ForEach(func(key, value LValue) {
		if _, visited := seen[key]; visited || key == LString("removed") {
			t.Fatalf("visited repeated or removed field %v", key)
		}
		seen[key] = value
		if key == LString("first") {
			table.RawSetString("removed", LNil)
			table.RawSetStringBool("added", LTrue)
			table.RawSetStringBool("promote", LTrue)
			table.RawSetStringText("first", "new")
		}
	})
	if len(seen) != 4 || seen[LString("first")] != LString("first") || table.smallStrings != nil {
		t.Fatalf("callback mutation produced %v", seen)
	}
}

func TestTableStringFieldUpdates(t *testing.T) {
	t.Run("typed updates invalidate materialized map values", func(t *testing.T) {
		table := newLTable(0, defaultHashCap+1)
		table.RawSetStringNumber("number", 1024.5)
		table.RawSetStringText("text", "old text")
		oldNumber := table.RawGetString("number")
		oldText := table.RawGetString("text")
		table.RawSetStringNumber("number", 2048.5)
		table.RawSetStringText("text", "new text")
		if got := table.RawGetString("number"); got != LNumber(2048.5) || oldNumber != LNumber(1024.5) {
			t.Fatalf("numeric update returned %v, previously returned %v", got, oldNumber)
		}
		if got := table.RawGetString("text"); got != LString("new text") || oldText != LString("old text") {
			t.Fatalf("text update returned %v, previously returned %v", got, oldText)
		}
	})

	t.Run("map field changes from number to text and back", func(t *testing.T) {
		table := newBenchmarkStringTable(6, 4)
		if got := table.RawGetString("number"); got != LNumber(1024.5) {
			t.Fatalf("initial number = %v", got)
		}
		table.RawSetStringText("number", "replacement")
		if got := table.RawGetString("number"); got != LString("replacement") {
			t.Fatalf("text replacement = %v", got)
		}
		table.RawSetStringNumber("number", 2048.5)
		if got := table.RawGetString("number"); got != LNumber(2048.5) {
			t.Fatalf("numeric replacement = %v", got)
		}
	})

	t.Run("captured compact values survive typed updates", func(t *testing.T) {
		table := newLTable(0, 4)
		table.RawSetStringNumber("number", 1024.5)
		table.RawSetStringText("text", "old text")
		oldNumber := table.RawGetString("number")
		oldText := table.RawGetString("text")
		table.RawSetStringNumber("number", 2048.5)
		table.RawSetStringText("text", "new text")
		if table.smallStrings == nil || table.strdict != nil {
			t.Fatal("updates should stay in the compact block")
		}
		if oldNumber != LNumber(1024.5) || oldText != LString("old text") {
			t.Fatalf("captured values changed to %v and %v", oldNumber, oldText)
		}
		if number, text := table.RawGetString("number"), table.RawGetString("text"); number != LNumber(2048.5) || text != LString("new text") {
			t.Fatalf("updated values = %v and %v", number, text)
		}
	})

	t.Run("generic writes reuse the incoming boxed value in map cells", func(t *testing.T) {
		table := newLTable(0, defaultHashCap+1)
		table.RawSetStringNumber("number", 1024.5)
		table.RawSetStringText("text", "old text")
		numberCell := table.strdict["number"].(*numberStringField)
		textCell := table.strdict["text"].(*textStringField)
		var number LValue = LNumber(2048.5)
		var text LValue = LString("new text")
		var readNumber, readText LValue
		allocs := testing.AllocsPerRun(100, func() {
			table.RawSetString("number", number)
			table.RawSetString("text", text)
			readNumber = table.RawGetString("number")
			readText = table.RawGetString("text")
		})
		if allocs != 0 || readNumber != number || readText != text {
			t.Fatalf("generic write and read returned %v and %v with %.3f allocations", readNumber, readText, allocs)
		}
		if table.strdict["number"] != numberCell || numberCell.boxed != number ||
			table.strdict["text"] != textCell || textCell.boxed != text {
			t.Fatal("generic writes must reuse the cells and retain the incoming boxed values")
		}
	})
}

func TestTableStringFieldHashReservation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hint    int
		compact bool
	}{
		{name: "maximum compact reservation promotes on sixth field", hint: defaultHashCap, compact: true},
		{name: "larger reservation starts in map", hint: defaultHashCap + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := newLTable(0, tc.hint)
			if tc.compact {
				if table.smallStrings == nil || int(table.smallStrings.hint) != tc.hint || table.strdict != nil {
					t.Fatal("compact block must retain the hash reservation")
				}
			} else if table.smallStrings != nil || table.strdict == nil {
				t.Fatal("large reservation must create the map directly")
			}
			for i := range smallStringFieldCap + 1 {
				table.RawSetStringNumber(strconv.Itoa(i), LNumber(i))
			}
			if table.smallStrings != nil || len(table.strdict) != smallStringFieldCap+1 {
				t.Fatal("all fields must be in the map")
			}
			for i := range smallStringFieldCap + 1 {
				if got := table.RawGetString(strconv.Itoa(i)); got != LNumber(i) {
					t.Fatalf("field %d = %v, want %d", i, got, i)
				}
			}
		})
	}
}

func TestTableCreateStringMap(t *testing.T) {
	state := NewState()
	t.Cleanup(state.Close)
	for _, hint := range []int{-1, 0, 8} {
		t.Run(strconv.Itoa(hint), func(t *testing.T) {
			table := state.CreateStringMapTable(hint)
			if table.Metatable != LNil || table.array != nil || table.smallStrings != nil ||
				table.strdict == nil || len(table.strdict) != 0 || len(table.keys) != 0 || table.k2i != nil {
				t.Fatal("expected an empty table backed by a string map")
			}
			if want := max(smallStringFieldCap+1, hint); cap(table.keys) != want {
				t.Fatalf("key capacity = %d, want %d", cap(table.keys), want)
			}
			for i := range 7 {
				table.RawSetString(strconv.Itoa(i), LNumber(i))
			}
			if table.smallStrings != nil || len(table.strdict) != 7 {
				t.Fatal("expected seven fields in the string map")
			}
			for i := range 7 {
				if got := table.strdict[strconv.Itoa(i)]; got != LNumber(i) {
					t.Fatalf("field %d = %v, want %d", i, got, i)
				}
			}
		})
	}
}

func TestTableStringFieldWarmAllocations(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{name: "four fields in compact block", size: 4},
		{name: "six fields in promoted map", size: 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tb := newBenchmarkStringTable(tc.size, 4)
			n := LNumber(1024.5)
			texts := []LString{"first value", "second value"}
			i := 0
			if allocs := testing.AllocsPerRun(1000, func() {
				n++
				tb.RawSetStringNumber("number", n)
			}); allocs != 0 {
				t.Fatalf("numeric update allocated %.3f times per op", allocs)
			}
			if allocs := testing.AllocsPerRun(1000, func() {
				i ^= 1
				tb.RawSetStringText("text", texts[i])
			}); allocs != 0 {
				t.Fatalf("text update allocated %.3f times per op", allocs)
			}
			stringFieldBenchmarkSink = tb.RawGetString("number")
			stringFieldBenchmarkSink = tb.RawGetString("text")
			if allocs := testing.AllocsPerRun(1000, func() {
				stringFieldBenchmarkSink = tb.RawGetString("number")
				stringFieldBenchmarkSink = tb.RawGetString("text")
			}); allocs != 0 {
				t.Fatalf("cached reads allocated %.3f times per op", allocs)
			}
		})
	}
}

var stringFieldBenchmarkSink LValue

func newBenchmarkStringTable(size, hint int) *LTable {
	tb := newLTable(0, hint)
	tb.RawSetStringNumber("number", 1024.5)
	tb.RawSetStringText("text", "initial text")
	for _, field := range []string{"flag", "extra", "fifth", "sixth"}[:size-2] {
		tb.RawSetStringBool(field, LFalse)
	}
	return tb
}

func BenchmarkTableStringFields(b *testing.B) {
	texts := make([]LString, 256)
	boxedNumbers := make([]LValue, len(texts))
	boxedTexts := make([]LValue, len(texts))
	for i := range texts {
		texts[i] = LString(strconv.Itoa(i + 1024))
		boxedNumbers[i] = LNumber(i+1024) + 0.5
		boxedTexts[i] = texts[i]
	}
	for _, size := range []int{4, 6} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			cases := []struct {
				name string
				run  func(*LTable, int)
			}{
				{"writeNumber", func(tb *LTable, i int) {
					tb.RawSetStringNumber("number", LNumber(i+1024)+0.5)
				}},
				{"writeText", func(tb *LTable, i int) {
					tb.RawSetStringText("text", texts[i%len(texts)])
				}},
				{"writeGeneric", func(tb *LTable, i int) {
					tb.RawSetString("number", boxedNumbers[i%len(boxedNumbers)])
					tb.RawSetString("text", boxedTexts[i%len(boxedTexts)])
				}},
				{"readStable", func(tb *LTable, _ int) {
					stringFieldBenchmarkSink = tb.RawGetString("number")
					stringFieldBenchmarkSink = tb.RawGetString("text")
				}},
				{"writeReadNumber", func(tb *LTable, i int) {
					tb.RawSetStringNumber("number", LNumber(i+1024)+0.5)
					stringFieldBenchmarkSink = tb.RawGetString("number")
				}},
				{"writeReadText", func(tb *LTable, i int) {
					tb.RawSetStringText("text", texts[i%len(texts)])
					stringFieldBenchmarkSink = tb.RawGetString("text")
				}},
				{"callback", func(tb *LTable, _ int) {
					tb.ForEach(func(_, v LValue) { stringFieldBenchmarkSink = v })
				}},
				{"changeType", func(tb *LTable, i int) {
					tb.RawSetStringText("number", texts[i%len(texts)])
					tb.RawSetStringNumber("number", LNumber(i+1024)+0.5)
				}},
			}
			for _, tc := range cases {
				b.Run(tc.name, func(b *testing.B) {
					tb := newBenchmarkStringTable(size, 4)
					stringFieldBenchmarkSink = tb.RawGetString("number")
					stringFieldBenchmarkSink = tb.RawGetString("text")
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						tc.run(tb, i)
					}
				})
			}
		})
	}
	for _, hint := range []int{0, 4, 8, 32} {
		b.Run("firstInsert/"+strconv.Itoa(hint), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				tb := newLTable(0, hint)
				tb.RawSetStringNumber("number", LNumber(i+1024)+0.5)
				tb.RawSetStringText("text", texts[i%len(texts)])
				stringFieldBenchmarkSink = tb
			}
		})
	}
	for _, materialized := range []bool{false, true} {
		b.Run("sixthField/materialized="+strconv.FormatBool(materialized), func(b *testing.B) {
			var tables [128]*LTable
			b.ReportAllocs()
			b.ResetTimer()
			for done := 0; done < b.N; {
				b.StopTimer()
				batch := tables[:min(len(tables), b.N-done)]
				for i := range batch {
					tb := newBenchmarkStringTable(5, 4)
					if materialized {
						stringFieldBenchmarkSink = tb.RawGetString("number")
						stringFieldBenchmarkSink = tb.RawGetString("text")
					}
					batch[i] = tb
				}
				b.StartTimer()
				for _, tb := range batch {
					tb.RawSetStringBool("sixth", LTrue)
				}
				done += len(batch)
			}
		})
	}
}
