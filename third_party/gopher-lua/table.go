package lua

const defaultArrayCap = 32
const defaultHashCap = 32

type stringFieldKind uint8

const (
	stringFieldReference stringFieldKind = iota
	stringFieldNumber
	stringFieldText
	stringFieldFalse
	stringFieldTrue
)

const smallStringFieldCap = 5

type smallStringFields struct {
	keys    [smallStringFieldCap]string
	texts   [smallStringFieldCap]LString
	boxed   [smallStringFieldCap]LValue
	numbers [smallStringFieldCap]LNumber
	kinds   [smallStringFieldCap]stringFieldKind
	count   uint8
	hint    uint8
}

type numberStringField struct {
	number LNumber
	boxed  LValue
}

type textStringField struct {
	text  LString
	boxed LValue
}

type lValueArraySorter struct {
	L      *LState
	Fn     *LFunction
	Values []LValue
}

func (lv lValueArraySorter) Len() int {
	return len(lv.Values)
}

func (lv lValueArraySorter) Swap(i, j int) {
	lv.Values[i], lv.Values[j] = lv.Values[j], lv.Values[i]
}

func (lv lValueArraySorter) Less(i, j int) bool {
	if lv.Fn != nil {
		lv.L.Push(lv.Fn)
		lv.L.Push(lv.Values[i])
		lv.L.Push(lv.Values[j])
		lv.L.Call(2, 1)
		return LVAsBool(lv.L.reg.Pop())
	}
	return lessThan(lv.L, lv.Values[i], lv.Values[j])
}

func newLTable(acap int, hcap int) *LTable {
	if acap < 0 {
		acap = 0
	}
	if hcap < 0 {
		hcap = 0
	}
	tb := &LTable{}
	tb.Metatable = LNil
	if acap != 0 {
		tb.array = make([]LValue, 0, acap)
	}
	if hcap > defaultHashCap {
		tb.strdict = make(map[string]any, hcap)
	} else if hcap != 0 {
		tb.smallStrings = &smallStringFields{hint: uint8(hcap)}
	}
	return tb
}

// Len returns length of this LTable without using __len.
func (tb *LTable) Len() int {
	if tb.array == nil {
		return 0
	}
	var prev LValue = LNil
	for i := len(tb.array) - 1; i >= 0; i-- {
		v := tb.array[i]
		if prev == LNil && v != LNil {
			return i + 1
		}
		prev = v
	}
	return 0
}

// Append appends a given LValue to this LTable.
func (tb *LTable) Append(value LValue) {
	if value != LNil {
		tb.RawSetInt(tb.Len()+1, value)
	}
}

// Insert inserts a given LValue at position `i` in this table.
func (tb *LTable) Insert(i int, value LValue) {
	if i > len(tb.array) {
		tb.RawSetInt(i, value)
		return
	}
	if i <= 0 {
		tb.RawSet(LNumber(i), value)
		return
	}
	i -= 1
	tb.array = append(tb.array, LNil)
	copy(tb.array[i+1:], tb.array[i:])
	tb.array[i] = value
	tb.extendArray()
}

// MaxN returns the largest positive numeric key, or zero if there is none.
func (tb *LTable) MaxN() LNumber {
	max := LNumber(tb.Len())
	for key := range tb.dict {
		if n, ok := key.(LNumber); ok && n > max {
			max = n
		}
	}
	return max
}

// Remove removes from this table the element at a given position.
func (tb *LTable) Remove(pos int) LValue {
	if tb.array == nil {
		return LNil
	}
	larray := len(tb.array)
	if larray == 0 {
		return LNil
	}
	i := pos - 1
	oldval := LNil
	switch {
	case i >= larray:
		// nothing to do
	case i == larray-1 || i < 0:
		oldval = tb.array[larray-1]
		tb.array = tb.array[:larray-1]
	default:
		oldval = tb.array[i]
		copy(tb.array[i:], tb.array[i+1:])
		tb.array[larray-1] = nil
		tb.array = tb.array[:larray-1]
	}
	return oldval
}

// RawSet sets a given LValue to a given index without the __newindex metamethod.
// It is recommended to use `RawSetString` or `RawSetInt` for performance
// if you already know the given LValue is a string or number.
func (tb *LTable) RawSet(key LValue, value LValue) {
	switch v := key.(type) {
	case LNumber:
		if isArrayKey(v) {
			tb.RawSetInt(int(v), value)
			return
		}
	case LString:
		tb.RawSetString(string(v), value)
		return
	}

	tb.RawSetH(key, value)
}

// RawSetInt sets a given LValue at a position `key` without the __newindex metamethod.
func (tb *LTable) RawSetInt(key int, value LValue) {
	tb.rawSetInt(key, value, false)
}

func (tb *LTable) rawSetInt(key int, value LValue, listField bool) {
	switch {
	case key < 1 || key >= MaxArrayIndex || key > len(tb.array)+1:
		tb.RawSetH(LNumber(key), value)
	case key <= len(tb.array):
		tb.array[key-1] = value
	// List fields can reserve space for following values even when nil.
	case value != LNil || listField && len(tb.array) < cap(tb.array):
		if tb.array == nil {
			tb.array = make([]LValue, 0, defaultArrayCap)
		}
		tb.array = append(tb.array, value)
		tb.extendArray()
	default:
		tb.RawSetH(LNumber(key), value)
	}
}

// Only consecutive keys can grow the array. Move any consecutive hash entries
// across the boundary so sequences still work when populated out of order.
func (tb *LTable) extendArray() {
	for len(tb.dict) != 0 && len(tb.array)+1 < MaxArrayIndex {
		key := LNumber(len(tb.array) + 1)
		value, ok := tb.dict[key]
		if !ok {
			return
		}
		tb.array = append(tb.array, value)
		if tb.k2i == nil {
			tb.rememberDeletedHashKey(key)
		}
		delete(tb.dict, key)
	}
}

// RawSetString sets a given LValue to a given string index without the __newindex metamethod.
func (tb *LTable) RawSetString(key string, value LValue) {
	if value == LNil {
		tb.deleteStringField(key)
		return
	}
	if fields, i := tb.prepareSmallStringField(key); fields != nil {
		switch scalar := value.(type) {
		case LNumber:
			fields.set(i, stringFieldNumber, scalar, "", value)
		case LString:
			fields.set(i, stringFieldText, 0, scalar, value)
		case LBool:
			fields.set(i, boolStringFieldKind(scalar), 0, "", nil)
		default:
			fields.set(i, stringFieldReference, 0, "", value)
		}
		return
	}
	previous, present := tb.strdict[key]
	switch field := previous.(type) {
	case *numberStringField:
		if number, ok := value.(LNumber); ok {
			field.number, field.boxed = number, value
			return
		}
	case *textStringField:
		if text, ok := value.(LString); ok {
			field.text, field.boxed = text, value
			return
		}
	}
	if !present {
		tb.prepareStringKey(key)
	}
	tb.strdict[key] = value
}

// RawSetStringNumber sets a numeric value without the __newindex metamethod.
func (tb *LTable) RawSetStringNumber(key string, value LNumber) {
	if fields, i := tb.prepareSmallStringField(key); fields != nil {
		fields.set(i, stringFieldNumber, value, "", nil)
		return
	}
	previous, present := tb.strdict[key]
	if field, ok := previous.(*numberStringField); ok {
		field.number, field.boxed = value, nil
		return
	}
	if !present {
		tb.prepareStringKey(key)
	}
	tb.strdict[key] = &numberStringField{number: value}
}

// RawSetStringText sets a string value without the __newindex metamethod.
func (tb *LTable) RawSetStringText(key string, value LString) {
	if fields, i := tb.prepareSmallStringField(key); fields != nil {
		fields.set(i, stringFieldText, 0, value, nil)
		return
	}
	previous, present := tb.strdict[key]
	if field, ok := previous.(*textStringField); ok {
		field.text, field.boxed = value, nil
		return
	}
	if !present {
		tb.prepareStringKey(key)
	}
	tb.strdict[key] = &textStringField{text: value}
}

// RawSetStringBool sets a boolean value without the __newindex metamethod.
func (tb *LTable) RawSetStringBool(key string, value LBool) {
	if fields, i := tb.prepareSmallStringField(key); fields != nil {
		fields.set(i, boolStringFieldKind(value), 0, "", nil)
		return
	}
	if _, present := tb.strdict[key]; !present {
		tb.prepareStringKey(key)
	}
	tb.strdict[key] = value
}

func boolStringFieldKind(value LBool) stringFieldKind {
	if value {
		return stringFieldTrue
	}
	return stringFieldFalse
}

func (fields *smallStringFields) find(key string) int {
	for i := 0; i < int(fields.count); i++ {
		if fields.keys[i] == key {
			return i
		}
	}
	return -1
}

func (fields *smallStringFields) set(i int, kind stringFieldKind, number LNumber, text LString, boxed LValue) {
	fields.kinds[i], fields.numbers[i], fields.texts[i], fields.boxed[i] = kind, number, text, boxed
}

func (tb *LTable) prepareSmallStringField(key string) (*smallStringFields, int) {
	if tb.strdict != nil {
		return nil, 0
	}
	if tb.smallStrings == nil {
		tb.smallStrings = &smallStringFields{hint: defaultHashCap}
	}
	fields := tb.smallStrings
	if i := fields.find(key); i >= 0 {
		return fields, i
	}
	if fields.count == smallStringFieldCap {
		tb.promoteStringFields(fields)
		return nil, 0
	}
	tb.prepareStringKey(key)
	i := int(fields.count)
	fields.keys[i] = key
	fields.count++
	return fields, i
}

func (tb *LTable) promoteStringFields(fields *smallStringFields) {
	values := make(map[string]any, max(smallStringFieldCap+1, int(fields.hint)))
	for i, key := range fields.keys {
		var value any = fields.boxed[i]
		switch fields.kinds[i] {
		case stringFieldNumber:
			if value == nil {
				value = &numberStringField{number: fields.numbers[i]}
			}
		case stringFieldText:
			if value == nil {
				value = &textStringField{text: fields.texts[i]}
			}
		case stringFieldFalse:
			value = LFalse
		case stringFieldTrue:
			value = LTrue
		}
		values[key] = value
	}
	tb.strdict, tb.smallStrings = values, nil
}

func (tb *LTable) prepareStringKey(key string) {
	if _, deleted := tb.deletedStringKeys[key]; deleted {
		delete(tb.deletedStringKeys, key)
		return
	}
	tb.rememberHashKey(LString(key))
}

func (tb *LTable) deleteStringField(key string) {
	if fields := tb.smallStrings; fields != nil {
		i := fields.find(key)
		if i < 0 {
			return
		}
		fields.count--
		last := int(fields.count)
		fields.keys[i] = fields.keys[last]
		fields.set(i, fields.kinds[last], fields.numbers[last], fields.texts[last], fields.boxed[last])
		fields.keys[last] = ""
		fields.set(last, stringFieldReference, 0, "", nil)
	} else {
		if _, present := tb.strdict[key]; !present {
			return
		}
		delete(tb.strdict, key)
	}
	if tb.k2i == nil {
		// Keep deleted strings unboxed until a cursor needs the index.
		if tb.deletedStringKeys == nil {
			tb.deletedStringKeys = make(map[string]struct{})
		}
		tb.deletedStringKeys[key] = struct{}{}
	}
}

func (tb *LTable) hasStringField(key string) bool {
	if fields := tb.smallStrings; fields != nil {
		return fields.find(key) >= 0
	}
	_, present := tb.strdict[key]
	return present
}

func (tb *LTable) stringFieldCount() int {
	if fields := tb.smallStrings; fields != nil {
		return int(fields.count)
	}
	return len(tb.strdict)
}

// RawSetH sets a given LValue to a given index without the __newindex metamethod.
func (tb *LTable) RawSetH(key LValue, value LValue) {
	if s, ok := key.(LString); ok {
		tb.RawSetString(string(s), value)
		return
	}
	if value == LNil {
		if tb.k2i == nil {
			if _, ok := tb.dict[key]; ok {
				tb.rememberDeletedHashKey(key)
			}
		}
		delete(tb.dict, key)
		return
	}
	if tb.dict == nil {
		tb.dict = make(map[LValue]LValue, tb.stringFieldCount())
	}
	if tb.k2i != nil {
		tb.rememberHashKey(key)
	} else if _, present := tb.dict[key]; !present {
		if _, deleted := tb.deletedHashKeys[key]; deleted {
			delete(tb.deletedHashKeys, key)
		} else {
			tb.rememberHashKey(key)
		}
	}
	tb.dict[key] = value
}

func (tb *LTable) rememberDeletedHashKey(key LValue) {
	if tb.deletedHashKeys == nil {
		tb.deletedHashKeys = make(map[LValue]struct{})
	}
	tb.deletedHashKeys[key] = struct{}{}
}

func (tb *LTable) rememberHashKey(key LValue) {
	if _, ok := tb.k2i[key]; ok {
		return
	}
	live := len(tb.dict) + tb.stringFieldCount()
	// Deletion preserves the cursor for next. Inserting a new key may invalidate it.
	if len(tb.keys)-live > live+defaultHashCap {
		keys := make([]LValue, 0, live+1)
		for _, existing := range tb.keys {
			if tb.hasHashKey(existing) {
				keys = append(keys, existing)
			}
		}
		tb.keys = keys
		tb.deletedHashKeys = nil
		tb.deletedStringKeys = nil
		if tb.k2i != nil {
			tb.indexHashKeys(live + 1)
		}
	}
	if tb.k2i != nil {
		tb.k2i[key] = len(tb.keys)
	}
	if tb.keys == nil {
		tb.keys = make([]LValue, 0, 4)
	}
	tb.keys = append(tb.keys, key)
}

func (tb *LTable) hasHashKey(key LValue) bool {
	if s, ok := key.(LString); ok {
		return tb.hasStringField(string(s))
	}
	_, present := tb.dict[key]
	return present
}

func (tb *LTable) indexHashKeys(capacity int) {
	tb.k2i = make(map[LValue]int, capacity)
	for i, key := range tb.keys {
		tb.k2i[key] = i
	}
}

// RawGet returns an LValue associated with a given key without __index metamethod.
func (tb *LTable) RawGet(key LValue) LValue {
	switch v := key.(type) {
	case LNumber:
		if isArrayKey(v) && int(v) <= len(tb.array) {
			return tb.array[int(v)-1]
		}
	case LString:
		return tb.RawGetString(string(v))
	}
	if tb.dict == nil {
		return LNil
	}
	if v, ok := tb.dict[key]; ok {
		return v
	}
	return LNil
}

// RawGetInt returns an LValue at position `key` without __index metamethod.
func (tb *LTable) RawGetInt(key int) LValue {
	if key >= 1 && key <= len(tb.array) {
		return tb.array[key-1]
	}
	return tb.RawGetH(LNumber(key))
}

// RawGet returns an LValue associated with a given key without __index metamethod.
func (tb *LTable) RawGetH(key LValue) LValue {
	if s, sok := key.(LString); sok {
		return tb.RawGetString(string(s))
	}
	if tb.dict == nil {
		return LNil
	}
	if v, ok := tb.dict[key]; ok {
		return v
	}
	return LNil
}

// RawGetString returns an LValue associated with a given key without __index metamethod.
func (tb *LTable) RawGetString(key string) LValue {
	value, present := tb.getStringField(key)
	if present {
		return value
	}
	return LNil
}

func (tb *LTable) getStringField(key string) (LValue, bool) {
	if fields := tb.smallStrings; fields != nil {
		if i := fields.find(key); i >= 0 {
			return fields.value(i), true
		}
		return nil, false
	}
	field, present := tb.strdict[key]
	return mapStringFieldValue(field), present
}

func (fields *smallStringFields) value(i int) LValue {
	if boxed := fields.boxed[i]; boxed != nil {
		return boxed
	}
	switch fields.kinds[i] {
	case stringFieldNumber:
		fields.boxed[i] = fields.numbers[i]
	case stringFieldText:
		fields.boxed[i] = fields.texts[i]
	case stringFieldFalse:
		return LFalse
	case stringFieldTrue:
		return LTrue
	}
	return fields.boxed[i]
}

func mapStringFieldValue(field any) LValue {
	switch field := field.(type) {
	case *numberStringField:
		if field.boxed == nil {
			field.boxed = field.number
		}
		return field.boxed
	case *textStringField:
		if field.boxed == nil {
			field.boxed = field.text
		}
		return field.boxed
	case nil:
		return nil
	default:
		return field.(LValue)
	}
}

// ForEach iterates over this table of elements, yielding each in turn to a given function.
func (tb *LTable) ForEach(cb func(LValue, LValue)) {
	if tb.array != nil {
		for i, v := range tb.array {
			if v != LNil {
				cb(LNumber(i+1), v)
			}
		}
	}
	if fields := tb.smallStrings; fields != nil {
		// Callbacks can remove fields or promote the table.
		keys := fields.keys
		for _, key := range keys[:fields.count] {
			if value, present := tb.getStringField(key); present {
				cb(LString(key), value)
			}
		}
	} else {
		for key, field := range tb.strdict {
			cb(LString(key), mapStringFieldValue(field))
		}
	}
	if tb.dict != nil {
		for k, v := range tb.dict {
			if v != LNil {
				cb(k, v)
			}
		}
	}
}

// This function is equivalent to lua_next ( http://www.lua.org/manual/5.1/manual.html#lua_next ).
func (tb *LTable) Next(key LValue) (LValue, LValue) {
	index := 0
	start := key == LNil
	if n, ok := key.(LNumber); ok && isArrayKey(n) && int(n) <= len(tb.array) {
		index = int(n)
		start = true
	}

	hashStart := 0
	if start {
		for ; index < len(tb.array); index++ {
			if v := tb.array[index]; v != LNil {
				return LNumber(index + 1), v
			}
		}
	} else {
		if tb.k2i == nil {
			if len(tb.dict) == 0 && tb.stringFieldCount() == 0 {
				return LNil, LNil
			}
			tb.indexHashKeys(len(tb.keys))
			tb.deletedHashKeys = nil
			tb.deletedStringKeys = nil
		}
		hashStart = tb.k2i[key] + 1
	}
	if len(tb.dict) == 0 && tb.stringFieldCount() == 0 {
		return LNil, LNil
	}
	for i := hashStart; i < len(tb.keys); i++ {
		key := tb.keys[i]
		if v := tb.RawGetH(key); v != LNil {
			return key, v
		}
	}
	return LNil, LNil
}
