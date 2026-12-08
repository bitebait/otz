// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// IsInArray includes nonsequential keys, as in r3884.
func IsInArray(L *lua.LState) int {
	array, value := L.Get(1), L.Get(2)
	caseSensitive := ToBoolean(L.Get(3))
	isPrimitive := func(v lua.LValue) bool {
		switch v.Type() {
		case lua.LTBool, lua.LTNumber, lua.LTString:
			return true
		}
		return false
	}
	matches := func(v lua.LValue) bool {
		if s, ok := value.(lua.LString); ok && !caseSensitive {
			other, ok := v.(lua.LString)
			return ok && asciiEqualFold(string(s), string(other))
		}
		return v == value
	}
	var found bool
	if isPrimitive(value) {
		if table, ok := array.(*lua.LTable); ok {
			for key, item := table.Next(lua.LNil); key != lua.LNil; key, item = table.Next(key) {
				if !isPrimitive(item) {
					break
				}
				if matches(item) {
					found = true
					break
				}
			}
		} else {
			found = matches(array)
		}
	}
	L.Push(lua.LBool(found))
	return 1
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// VAHash uses the current config key and the first 32 hexadecimal digits of SHA-256.
func VAHash(key func() string) lua.LGFunction {
	return func(L *lua.LState) int {
		sum := sha256.Sum256([]byte(ToString(L.Get(1))))
		mac := hmac.New(sha512.New, []byte(key()))
		_, _ = mac.Write([]byte(hex.EncodeToString(sum[:sha256.Size/2])))
		out := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if !ToBoolean(L.Get(2)) {
			out = strings.ToLower(out)
		}
		L.Push(lua.LString(out))
		return 1
	}
}

// CheckName pushes whether the supplied name meets the character naming rules.
func CheckName(L *lua.LState) int {
	text := ToString(L.Get(1))
	forceUpper := L.GetTop() < 2 || ToBoolean(L.Get(2))
	L.Push(lua.LBool(validName(text, forceUpper)))
	return 1
}

func validName(text string, forceUpper bool) bool {
	lower := func(c byte) bool { return c >= 'a' && c <= 'z' }
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	if len(text) == 0 || !(upper(text[0]) || !forceUpper && lower(text[0])) {
		return false
	}
	beforeSpace, beforeQuote, beforeDash, repeated := 1, 1, 1, 0
	last := byte(' ')
	for i := 1; i < len(text); i++ {
		c := text[i]
		beforeEndOrSpace := i == len(text)-1 || text[i+1] == ' '
		if c == ' ' {
			if beforeSpace <= 1 || beforeEndOrSpace {
				return false
			}
			beforeSpace, beforeQuote, beforeDash = 0, 0, 0
			continue
		}
		beforeSpace++
		beforeQuote++
		beforeDash++
		switch c {
		case '\'':
			if beforeQuote <= 2 || beforeEndOrSpace {
				return false
			}
			beforeQuote = 0
		case '-':
			if beforeDash <= 2 || beforeEndOrSpace {
				return false
			}
			beforeDash = 0
		default:
			if !(lower(c) || upper(c) && text[i-1] == ' ') {
				return false
			}
		}
		if c == last {
			repeated++
			if repeated > 2 {
				return false
			}
		} else {
			repeated = 0
		}
		last = c
	}
	return true
}
