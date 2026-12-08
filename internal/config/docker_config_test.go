// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestDockerConfigMountsFileAndUsesAdvertisedAddress(t *testing.T) {
	const configFile = "./deploy/docker-config.lua"
	root := filepath.Join("..", "..")
	contents, err := os.ReadFile(filepath.Join(root, "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose := strings.ReplaceAll(string(contents), "\r\n", "\n")
	if !strings.Contains(compose, "\n  container_config:\n    file: "+configFile+"\n") {
		t.Fatalf("Compose container_config does not reference %s", configFile)
	}
	if !strings.Contains(compose, "\n      - source: container_config\n        target: /etc/otz/config.lua\n") {
		t.Fatal("Compose does not mount container_config at /etc/otz/config.lua")
	}

	t.Setenv("OTZ_PUBLIC_IP", "127.0.0.1")
	t.Setenv("OTZ_LOGIN_PORT", "7171")
	t.Setenv("OTZ_GAME_PORT", "7172")
	t.Setenv("OTZ_DB_PASSWORD", "test")

	state := lua.NewState()
	defer state.Close()
	// Compose supplies the two included files as mounts.
	state.SetGlobal("dofile", state.NewFunction(func(*lua.LState) int { return 0 }))
	state.SetGlobal("bindOnlyGlobalAddress", lua.LFalse)
	if err := state.DoFile(filepath.Join(root, configFile)); err != nil {
		t.Fatal(err)
	}
	if got := state.GetGlobal("bindOnlyGlobalAddress"); got != lua.LTrue {
		t.Errorf("bindOnlyGlobalAddress = %v, want true", got)
	}
	if got := state.GetGlobal("ip"); got != lua.LString("127.0.0.1") {
		t.Errorf("ip = %v, want 127.0.0.1", got)
	}
}
