// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

var (
	OSNames  = []string{"mtime"}
	StdNames = []string{"cout", "clog", "cerr", "md5", "sha1", "sha256", "sha512"}
)

// OSFuncs exposes os.mtime as Unix milliseconds.
func OSFuncs() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"mtime": func(L *lua.LState) int {
			L.Push(lua.LNumber(time.Now().UnixMilli()))
			return 1
		},
	}
}

// StdFuncs falls back to stderr when the log writer is nil.
func StdFuncs(stdout, clog, cerr io.Writer) map[string]lua.LGFunction {
	if stdout == nil {
		stdout = os.Stdout
	}
	if clog == nil {
		clog = os.Stderr
	}
	if cerr == nil {
		cerr = os.Stderr
	}
	return map[string]lua.LGFunction{
		"cout": exposeLog(stdout),
		"clog": exposeLog(clog),
		"cerr": exposeLog(cerr),
		"md5":  stdHash(md5.New),
		"sha1": stdHash(sha1.New),

		"sha256": stdHash(sha256.New),
		"sha512": stdHash(sha512.New),
	}
}

func exposeLog(w io.Writer) lua.LGFunction {
	return func(L *lua.LState) int {
		params := L.GetTop()
		data := make([]string, 0, params)
		for i := 0; i < params; i++ {
			data = append(data, ToString(ArgFromTop(L, i+1)))
		}
		for i := len(data) - 1; i >= 0; i-- {
			_, _ = io.WriteString(w, data[i]+"\n")
		}
		L.Push(lua.LNumber(len(data)))
		return 1
	}
}

func stdHash(newHash func() hash.Hash) lua.LGFunction {
	return func(L *lua.LState) int {
		upper := false
		n := 1
		if L.GetTop() > 1 {
			upper = topNumber(L, 1) != 0
			n = 2
		}
		h := newHash()
		_, _ = io.WriteString(h, ToString(ArgFromTop(L, n)))
		out := hex.EncodeToString(h.Sum(nil))
		if upper {
			out = strings.ToUpper(out)
		}
		L.Push(lua.LString(out))
		return 1
	}
}
