// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"io"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/script"
)

func (s *Server) newScriptRuntime(stdout io.Writer) {
	cfg := s.Config
	stack := luavm.NewEnvStack(s.out)
	binder := script.NewBinder(script.BinderOptions{Stdout: stdout, Clog: s.out, Cerr: s.out, Stack: stack})
	s.scriptDeps = &script.Deps{
		DataDir:          cfg.String(config.DataDirectory),
		ModsDir:          "mods/",
		Stack:            stack,
		Binder:           binder,
		Config:           cfg,
		ConfigHolder:     s.ConfigHolder,
		CurrentVocations: func() *datapack.Vocations { return s.Game.Vocations },
		Scheduler:        scheduler{s.Queue},
		EFile: func(file, text string, newLine bool) {
			if s.Logger != nil {
				s.Logger.EFile(file, text, newLine)
			}
		},
	}
	host{s}.bindScriptPorts(s.scriptDeps)
	s.Scripts = script.NewScriptRuntime(s.scriptDeps)
	if threshold := cfg.Observability().SlowScriptThreshold; threshold > 0 {
		s.Scripts.SetSlowScriptThreshold(threshold)
	}
}

func (s *Server) loadScripts(stdout io.Writer) error {
	cfg := s.Config
	d := s.scriptDeps
	d.Items, d.Vocations = s.Items, s.Vocations
	d.Accounts = s.Game.Accounts
	d.Moderation = s.Game.Moderation
	d.GlobalStorage = s.Game.Metadata
	s.Scripts.InitScriptSystems()
	s.Game.Scripts = &scriptHooks{Hooks: script.NewHooks(s.Scripts), server: s}
	if cfg.Bool(config.ScriptSystem) {
		s.out.line(">> Loading script systems")
		if !s.Scripts.LoadSystem() {
			return s.startupError("")
		}
	}
	s.out.line(">> Loading mods...")
	s.installModHandlers()
	if !s.Scripts.LoadMods() {
		return s.startupError("")
	}
	return nil
}
