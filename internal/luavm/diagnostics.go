// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const (
	missingAPIWindow = 60 * time.Second
	missingAPIKeys   = 256
)

type diagnosticKey struct {
	file                 string
	line                 int
	callback, missingAPI string
}

type missingAPIDiagnostics struct {
	until               time.Time
	seen                map[diagnosticKey]struct{}
	repeated, overLimit int
	now                 func() time.Time
}

var (
	luaErrorPosition = regexp.MustCompile(`^(.+?):([0-9]+):(?: |$)`)
	luaAPIName       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
)

func (in *Interface) reportCallError(err error) {
	var api *lua.ApiError
	var traceback string
	if errors.As(err, &api) {
		traceback = api.StackTrace
	}
	in.stack.reportError("", errText(err), traceback)
}

func (env *Env) missingAPIDiagnostic(desc, traceback string) diagnosticKey {
	message, inlineTrace, _ := strings.Cut(desc, "\n")
	suffix := ": " + ErrNotImplemented.Error()
	if !strings.HasSuffix(strings.TrimSpace(message), suffix) {
		return diagnosticKey{}
	}
	file, line, prefix := luaDiagnosticPosition(message)
	api := strings.TrimSuffix(strings.TrimSpace(message[len(prefix):]), suffix)
	if !luaAPIName.MatchString(api) {
		return diagnosticKey{}
	}
	if line == 0 {
		for frame := range strings.SplitSeq(inlineTrace+"\n"+traceback, "\n") {
			file, line, _ = luaDiagnosticPosition(strings.TrimSpace(frame))
			if line > 0 {
				break
			}
		}
	}
	if line == 0 {
		return diagnosticKey{}
	}
	source, callback := env.diagnosticSource, env.diagnosticCallback
	scriptID := env.ScriptID
	if env.CallbackID != 0 {
		scriptID = env.CallbackID
	}
	label := env.Interface.GetScript(scriptID)
	if scriptID != EventIDLoading {
		var name string
		if colon := strings.LastIndexByte(label, ':'); colon >= 0 {
			label, name = label[:colon], label[colon+1:]
		}
		if callback == "" {
			callback = name
		}
	}
	if env.diagnosticEvent != "" {
		callback += " (" + env.diagnosticEvent + ")"
	}
	for _, candidate := range []string{source, label} {
		if candidate != "" && chunkID(candidate) == file {
			file = candidate
			break
		}
	}
	return diagnosticKey{file: file, line: line, callback: callback, missingAPI: api}
}

func luaDiagnosticPosition(line string) (file string, number int, prefix string) {
	if match := luaErrorPosition.FindStringSubmatch(line); match != nil {
		number, err := strconv.Atoi(match[2])
		if err != nil {
			// Keep the prefix so the API name can still be paired with a traceback frame.
			return "", 0, match[0]
		}
		return match[1], number, match[0]
	}
	return "", 0, ""
}

func (k diagnosticKey) writeTo(b *strings.Builder) {
	fmt.Fprintf(b, "Lua API unavailable at %s:%d", k.file, k.line)
	if k.callback != "" {
		fmt.Fprintf(b, " in %s", k.callback)
	}
	fmt.Fprintf(b, " (%s)\n", k.missingAPI)
}

func (d *missingAPIDiagnostics) emit(in *Interface, key diagnosticKey) bool {
	if d.seen == nil && key.missingAPI == "" {
		return true
	}
	now := time.Now
	if d.now != nil {
		now = d.now
	}
	at := now()
	if d.seen != nil && !at.Before(d.until) {
		d.flush(in)
	}
	if key.missingAPI == "" {
		return true
	}
	if d.seen == nil {
		d.until = at.Add(missingAPIWindow)
		d.seen = make(map[diagnosticKey]struct{})
	}
	if _, ok := d.seen[key]; ok {
		d.repeated++
		return false
	}
	if len(d.seen) == missingAPIKeys {
		d.overLimit++
		return false
	}
	d.seen[key] = struct{}{}
	return true
}

func (d *missingAPIDiagnostics) flush(in *Interface) {
	if d.repeated != 0 || d.overLimit != 0 {
		in.stack.Logf(fmt.Sprintf("[Lua diagnostics - %s] Suppressed %d repeated and %d over-limit missing API errors\n",
			in.Name, d.repeated, d.overLimit))
	}
	d.seen = nil
	d.until = time.Time{}
	d.repeated, d.overLimit = 0, 0
}
