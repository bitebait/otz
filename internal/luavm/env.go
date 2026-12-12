// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"io"
	"strings"
)

const (
	// EventIDLoading identifies the script environment while loading a file.
	EventIDLoading int32 = 1
	// EventIDUser is the first ID returned by GetEvent.
	EventIDUser int32 = 1000
)

// Env identifies the script, callback, or timer. Ext holds the script package's game state.
type Env struct {
	ScriptID   int32
	CallbackID int32
	TimerEvent bool
	Event      string
	Interface  *Interface

	Ext any

	diagnosticSource   string
	diagnosticCallback string
	diagnosticEvent    string
}

// SetScriptID associates the environment with a script and its Lua interface.
func (e *Env) SetScriptID(scriptID int32, in *Interface) {
	e.ScriptID = scriptID
	e.Interface = in
}

// SetTimerEvent marks the environment as running a timer callback.
func (e *Env) SetTimerEvent() { e.TimerEvent = true }

// SetDiagnosticContext identifies the registered entry point for diagnostic output.
func (e *Env) SetDiagnosticContext(source, callback, event string) {
	e.diagnosticSource, e.diagnosticCallback, e.diagnosticEvent = source, callback, event
}

// SetCallbackID rejects nested callbacks.
func (e *Env) SetCallbackID(callbackID int32, in *Interface) bool {
	if e.CallbackID == 0 {
		e.CallbackID = callbackID
		e.Interface = in
		return true
	}
	if e.Interface != nil {
		e.Interface.ErrorEx("setCallbackId", "Nested callbacks!")
	}
	return false
}

// ResetCallback clears the callback ID on the environment.
func (e *Env) ResetCallback() { e.CallbackID = 0 }

func (e *Env) reset(hook func(*Env)) {
	e.ScriptID, e.CallbackID = 0, 0
	e.TimerEvent = false
	e.Interface = nil
	e.SetDiagnosticContext("", "", "")
	if hook != nil {
		hook(e)
	}
}

// EnvStack holds the environments reserved by nested Lua calls.
type EnvStack struct {
	envs  [MaxEnvDepth]Env
	index int

	Log io.Writer
	// ResetHook clears Ext when an environment is released.
	ResetHook func(*Env)
	// ReleaseHook observes the VM of each released environment before IdleHook.
	ReleaseHook func(*Interface, int32)
	// LoadHook prepares Ext before the caller's load setup.
	LoadHook func(*Env)
	// IdleHook runs after the outermost script leaves the stack.
	IdleHook func()
	// ObserveError runs on the VM owner before the Lua log filter.
	ObserveError func(function, description string)
}

// NewEnvStack creates an empty environment stack with the given log writer.
func NewEnvStack(log io.Writer) *EnvStack {
	return &EnvStack{index: -1, Log: log}
}

// Reserve reserves the next environment and reports whether the stack had room.
func (s *EnvStack) Reserve() bool {
	s.index++
	if s.index > MaxEnvDepth-1 {
		s.index--
		return false
	}
	return true
}

// Release releases the current environment and restores the previous one.
func (s *EnvStack) Release() {
	if s.index >= 0 {
		env := &s.envs[s.index]
		in, scriptID := env.Interface, env.ScriptID
		env.reset(s.ResetHook)
		if s.ReleaseHook != nil {
			s.ReleaseHook(in, scriptID)
		}
		s.index--
		if s.index == -1 && s.IdleHook != nil {
			s.IdleHook()
		}
	}
}

// ForEachSlot includes released slots, which can retain state.
func (s *EnvStack) ForEachSlot(fn func(*Env)) {
	for i := range s.envs {
		fn(&s.envs[i])
	}
}

// Depth returns the number of reserved environments.
func (s *EnvStack) Depth() int { return s.index + 1 }

// Env returns the current environment and panics if none is reserved.
func (s *EnvStack) Env() *Env {
	if s.index < 0 || s.index >= MaxEnvDepth {
		panic("luavm: getEnv called without a reserved environment")
	}
	return &s.envs[s.index]
}

func (s *EnvStack) current() *Env {
	if s.index < 0 || s.index >= MaxEnvDepth {
		return nil
	}
	return &s.envs[s.index]
}

// Logf writes the supplied text to the configured log.
func (s *EnvStack) Logf(text string) {
	if s.Log != nil {
		_, _ = io.WriteString(s.Log, text)
	}
}

// Error reports the diagnostic using the current script environment.
func (s *EnvStack) Error(function, desc string) {
	s.reportError(function, desc, "")
}

func (s *EnvStack) reportError(function, desc, traceback string) {
	if s.ObserveError != nil {
		s.ObserveError(function, desc)
	}
	env := s.current()
	var script, callback int32
	var timer bool
	var event string
	var in *Interface
	if env != nil {
		script, event, in, callback, timer = env.ScriptID, env.Event, env.Interface, env.CallbackID, env.TimerEvent
	}

	var key diagnosticKey
	var b strings.Builder
	if in != nil {
		if !in.Errors {
			return
		}
		key = env.missingAPIDiagnostic(desc, traceback)
		if !in.diagnostics.emit(in, key) {
			return
		}
		b.WriteString("\n[Error - " + in.Name + "] \n")
		if callback != 0 {
			b.WriteString("In a callback: " + in.GetScript(callback) + "\n")
		}
		if timer {
			if callback != 0 {
				b.WriteString("from")
			} else {
				b.WriteString("In")
			}
			b.WriteString(" a timer event called from: \n")
		}
		b.WriteString(in.GetScript(script) + "\n")
		if key.missingAPI != "" {
			key.writeTo(&b)
		}
		b.WriteString("Description: ")
	} else {
		b.WriteString("\n[Lua Error] ")
	}
	b.WriteString(event + "\n")
	if function != "" {
		b.WriteString("(" + function + ") ")
	}
	b.WriteString(desc + "\n")
	s.Logf(b.String())
}
