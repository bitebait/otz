// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func TestMissingAPIDiagnosticsPreserveCallback(t *testing.T) {
	for _, tc := range []struct {
		name, path, newline string
	}{
		{"unix-lf", "/datapack/scripts/callback.lua", "\n"},
		{"windows-crlf", `C:\datapack\creaturescripts\scripts\long-directory-name\callback.lua`, "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			var observed []string
			now := time.Unix(123, 0)
			stack := NewEnvStack(&log)
			stack.ObserveError = func(_, desc string) { observed = append(observed, desc) }
			in := New(Options{Name: "Events", Stack: stack, Register: func(in *Interface) {
				L := in.State()
				api := L.NewTable()
				L.SetField(api, "missing", L.NewFunction(NotImplemented("legacy.missing")))
				L.SetGlobal("legacy", api)
			}})
			in.diagnostics.now = func() time.Time { return now }
			in.InitState()
			t.Cleanup(in.Close)
			source := strings.Join([]string{
				"function onUse()",
				"  calls = (calls or 0) + 1",
				"  legacy.missing()",
				"end",
				"function onSay() legacy.missing() end",
				"function caught()",
				"  caughtOK, caughtError = pcall(legacy.missing)",
				"  return true",
				"end",
				"function ordinary() error('ordinary failure') end",
			}, tc.newline)
			if !in.LoadChunkWith(tc.path, []byte(source), nil) {
				t.Fatal(&log)
			}
			onUse, onSay, caught, ordinary := in.GetEvent("onUse"), in.GetEvent("onSay"), in.GetEvent("caught"), in.GetEvent("ordinary")
			run := func(id int32, want bool) {
				t.Helper()
				if !in.ReserveEnv() {
					t.Fatal("reserve callback environment")
				}
				defer in.ReleaseEnv()
				in.Env().SetScriptID(id, in)
				if !in.PushFunction(id) {
					t.Fatal("push callback")
				}
				if got := in.CallFunction(0); got != want {
					t.Fatalf("callback result = %v, want %v", got, want)
				}
				if got := in.State().GetTop(); got != 0 {
					t.Fatalf("stack top = %d, want 0", got)
				}
			}
			run(onUse, false)
			run(onUse, false)
			run(onSay, false)
			run(caught, true)
			first := "Lua API unavailable at " + tc.path + ":3 in onUse (legacy.missing)"
			second := "Lua API unavailable at " + tc.path + ":5 in onSay (legacy.missing)"
			if strings.Count(log.String(), first) != 1 || strings.Count(log.String(), second) != 1 {
				t.Fatalf("diagnostics = %s", &log)
			}
			if len(observed) != 3 || observed[0] != observed[1] || strings.Contains(observed[0], first) {
				t.Fatalf("observed errors = %q", observed)
			}
			if L := in.State(); L.GetGlobal("calls") != lua.LNumber(2) ||
				L.GetGlobal("caughtOK") != lua.LFalse ||
				!strings.HasSuffix(L.GetGlobal("caughtError").String(), NotImplementedText("legacy.missing")) {
				t.Fatalf("calls or pcall changed: %v, %v, %v", L.GetGlobal("calls"), L.GetGlobal("caughtOK"), L.GetGlobal("caughtError"))
			}
			now = now.Add(missingAPIWindow)
			run(ordinary, false)
			run(onUse, false)
			if got := log.String(); strings.Count(got, first) != 2 ||
				!strings.Contains(got, "Suppressed 1 repeated and 0 over-limit missing API errors") ||
				!strings.Contains(got, "ordinary failure") {
				t.Fatalf("diagnostics after expiration = %s", got)
			}
		})
	}
}

func TestMissingAPIDiagnosticsAreBoundedAndResetOnReload(t *testing.T) {
	var log bytes.Buffer
	stack := NewEnvStack(&log)
	first := New(Options{Name: "First", Stack: stack})
	second := New(Options{Name: "Second", Stack: stack})
	now := time.Unix(123, 0)
	for _, in := range []*Interface{first, second} {
		in.diagnostics.now = func() time.Time { return now }
		in.InitState()
		t.Cleanup(in.Close)
	}
	if !stack.Reserve() {
		t.Fatal("reserve environment")
	}
	defer stack.Release()
	for line := 1; line <= missingAPIKeys+2; line++ {
		stack.Env().SetScriptID(EventIDLoading, first)
		stack.Error("", fmt.Sprintf("callback.lua:%d: %s", line, NotImplementedText("legacy.missing")))
	}
	message := "callback.lua:1: " + NotImplementedText("legacy.missing")
	stack.Error("", message)
	stack.Env().SetScriptID(EventIDLoading, second)
	stack.Error("", message)
	if got := len(first.diagnostics.seen); got != missingAPIKeys {
		t.Fatalf("first VM tracked %d keys, want %d", got, missingAPIKeys)
	}
	if got := len(second.diagnostics.seen); got != 1 {
		t.Fatalf("second VM tracked %d keys, want 1", got)
	}
	first.ReInitState()
	stack.Env().SetScriptID(EventIDLoading, first)
	stack.Error("", message)
	if got := log.String(); strings.Count(got, "Lua API unavailable at callback.lua:1 (") != 3 ||
		!strings.Contains(got, "Suppressed 1 repeated and 2 over-limit missing API errors") {
		t.Fatalf("unexpected diagnostic counts after reload: first occurrence count %d", strings.Count(got, "Lua API unavailable at callback.lua:1 ("))
	}
}

func TestMissingAPIDiagnosticUsesTracebackWhenMessageHasNoPosition(t *testing.T) {
	in := New(Options{Stack: NewEnvStack(nil)})
	env := Env{Interface: in, ScriptID: EventIDLoading}
	env.SetDiagnosticContext("", "onThink", "")
	apiError := NotImplementedText("legacy.missing")
	const invalidPosition = "think.lua:99999999999999999999: "
	trace := "stack traceback:\n\t[G]: in function 'missing'\n\t" + invalidPosition + "in main chunk\n\tC:\\scripts\\think.lua:14: in main chunk"
	want := diagnosticKey{file: `C:\scripts\think.lua`, line: 14, callback: "onThink", missingAPI: "legacy.missing"}
	for _, tc := range []struct {
		name, message string
	}{
		{"missing-position", apiError},
		{"line-overflow", invalidPosition + apiError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := env.missingAPIDiagnostic(tc.message, ""); got != (diagnosticKey{}) {
				t.Fatalf("diagnostic without a source position = %+v", got)
			}
			if got := env.missingAPIDiagnostic(tc.message, trace); got != want {
				t.Fatalf("diagnostic from traceback = %+v, want %+v", got, want)
			}
		})
	}
}
