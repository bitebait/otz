// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/luavm"
	lua "github.com/yuin/gopher-lua"
)

func TestConfigTemplateSetsOTZIdentity(t *testing.T) {
	state := lua.NewState()
	defer state.Close()
	state.SetContext(t.Context())
	luavm.FixLoaders(state)
	if err := luavm.DoFile(state, filepath.Join("..", "..", "config.lua.dist")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		key  string
		want lua.LString
	}{
		{"motd", "Welcome to OTZ!"},
		{"serverName", "OTZ"},
		{"loginMessage", "Welcome to OTZ!"},
		{"ownerEmail", ""},
		{"url", ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			if got := state.GetGlobal(tc.key); got != tc.want {
				t.Errorf("got %s %q, want string %q", got.Type(), got.String(), tc.want)
			}
		})
	}
}

func TestConfigTemplateUsesSQLite(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.String(config.SqlType); got != "sqlite" {
		t.Errorf("sqlType = %q, want sqlite", got)
	}
	if got := cfg.String(config.SqlFile); got != defaultSQLiteFile {
		t.Errorf("sqlFile = %q, want %q", got, defaultSQLiteFile)
	}
}
