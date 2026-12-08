// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sort"

	"github.com/bitebait/otz/internal/otb"
)

type attrKind uint8

const (
	attrNone    attrKind = 0
	attrString  attrKind = 1
	attrInteger attrKind = 2
	attrFloat   attrKind = 3
	attrBoolean attrKind = 4
)

type attribute struct {
	kind attrKind
	s    string
	i    int32
	f    float32
	b    bool
}

// ItemAttributes stores the optional typed attributes of an item.
type ItemAttributes struct {
	m map[string]attribute
}

// Len returns the number of stored attributes.
func (a *ItemAttributes) Len() int { return len(a.m) }

func (a *ItemAttributes) set(key string, v attribute) {
	if a.m == nil {
		a.m = make(map[string]attribute)
	}
	a.m[key] = v
}

// Erase deletes the value for the given key.
func (a *ItemAttributes) Erase(key string) { delete(a.m, key) }

// SetString sets a string attribute.
func (a *ItemAttributes) SetString(key, v string) { a.set(key, attribute{kind: attrString, s: v}) }

// SetInt sets an integer attribute.
func (a *ItemAttributes) SetInt(key string, v int32) {
	a.set(key, attribute{kind: attrInteger, i: v})
}

// SetFloat sets a floating-point attribute.
func (a *ItemAttributes) SetFloat(key string, v float32) {
	a.set(key, attribute{kind: attrFloat, f: v})
}

// SetBool sets a Boolean attribute.
func (a *ItemAttributes) SetBool(key string, v bool) { a.set(key, attribute{kind: attrBoolean, b: v}) }

// String returns the value of a string attribute.
func (a *ItemAttributes) String(key string) (string, bool) {
	if v, ok := a.m[key]; ok && v.kind == attrString {
		return v.s, true
	}
	return "", false
}

// Int returns the value of an integer attribute.
func (a *ItemAttributes) Int(key string) (int32, bool) {
	if v, ok := a.m[key]; ok && v.kind == attrInteger {
		return v.i, true
	}
	return 0, false
}

// Float returns the value of a floating-point attribute.
func (a *ItemAttributes) Float(key string) (float32, bool) {
	if v, ok := a.m[key]; ok && v.kind == attrFloat {
		return v.f, true
	}
	return 0, false
}

// Bool returns the value of a Boolean attribute.
func (a *ItemAttributes) Bool(key string) (bool, bool) {
	if v, ok := a.m[key]; ok && v.kind == attrBoolean {
		return v.b, true
	}
	return false, false
}

// HasString reports whether the key holds a string.
func (a *ItemAttributes) HasString(key string) bool { _, ok := a.String(key); return ok }

// HasInt reports whether the key holds an integer.
func (a *ItemAttributes) HasInt(key string) bool { _, ok := a.Int(key); return ok }

// HasFloat reports whether the key holds a floating-point value.
func (a *ItemAttributes) HasFloat(key string) bool { _, ok := a.Float(key); return ok }

// HasBool reports whether the key holds a Boolean value.
func (a *ItemAttributes) HasBool(key string) bool { _, ok := a.Bool(key); return ok }

func (a *ItemAttributes) clone() ItemAttributes {
	if a.m == nil {
		return ItemAttributes{}
	}
	m := make(map[string]attribute, len(a.m))
	for k, v := range a.m {
		m[k] = v
	}
	return ItemAttributes{m}
}

// UnserializeMap decodes a serialized item attribute map.
func (a *ItemAttributes) UnserializeMap(ps *otb.PropStream) bool {
	n, ok := ps.Short()
	if !ok {
		return true
	}
	if a.m == nil {
		a.m = make(map[string]attribute)
	}
	for ; n > 0; n-- {
		key, ok := ps.String()
		if !ok {
			return false
		}
		attr, ok := unserializeAttribute(ps)
		if !ok {
			return false
		}
		a.m[key] = attr
	}
	return true
}

func unserializeAttribute(ps *otb.PropStream) (attribute, bool) {
	t, ok := ps.Byte()
	if !ok {
		return attribute{}, false
	}
	switch attrKind(t) {
	case attrNone:
		return attribute{}, true
	case attrString:
		v, ok := ps.LongString()
		return attribute{kind: attrString, s: v}, ok
	case attrInteger:
		v, ok := ps.Long()
		return attribute{kind: attrInteger, i: int32(v)}, ok
	case attrFloat:
		v, ok := ps.Float()
		return attribute{kind: attrFloat, f: v}, ok
	case attrBoolean:
		v, ok := ps.Byte()
		return attribute{kind: attrBoolean, b: v != 0}, ok
	}
	return attribute{}, false
}

// SerializeMap writes attributes in bytewise key order for stable output.
func (a *ItemAttributes) SerializeMap(w *otb.PropWriteStream) {
	keys := make([]string, 0, len(a.m))
	for k := range a.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 0xFFFF {
		keys = keys[:0xFFFF]
	}
	w.AddShort(uint16(len(keys)))
	for _, k := range keys {
		if len(k) > 0xFFFF {
			w.AddString(k[:0xFFFF])
		} else {
			w.AddString(k)
		}
		a.m[k].serialize(w)
	}
}

func (v attribute) serialize(w *otb.PropWriteStream) {
	w.AddByte(uint8(v.kind))
	switch v.kind {
	case attrString:
		w.AddLongString(v.s)
	case attrInteger:
		w.AddLong(uint32(v.i))
	case attrFloat:
		w.AddFloat(v.f)
	case attrBoolean:
		if v.b {
			w.AddByte(1)
		} else {
			w.AddByte(0)
		}
	}
}
