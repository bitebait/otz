// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestModListAndLoadModLib(t *testing.T) {
	f := newFixture(t)
	f.write("mods/00-enabled.xml", `<mod name="Example" enabled="true" author="Author" version="2.5" contact="Contact">
		<description>Enabled description</description>
		<lib name="TestLib"><![CDATA[libRuns = (libRuns or 0) + 1; return libRuns]]></lib>
		<config name="Semicolon"><![CDATA[local = 5]]></config>
	</mod>`)
	f.write("mods/10-disabled.xml", `<mod name="Other" enabled="false" contact="Else">
		<lib name="Disabled"><![CDATA[return true]]></lib>
	</mod>`)
	m := NewScriptManager(f.d)
	in := m.Actions.Interface()
	if !in.LoadBuffer(`assert(#getModList() == 0)`) || !m.LoadMods() {
		t.Fatal(f.takeLog())
	}
	f.takeLog()
	if !in.LoadBuffer(`
		local list = getModList()
		assert(#list == 2 and list[0] == nil)
		local disabled, enabled = list[1], list[2]
		assert(disabled.name == "false" and disabled.file == "10-disabled.xml" and disabled.enabled == false)
		assert(disabled.description == "" and disabled.author == "" and disabled.version == "" and disabled.contact == "Else")
		assert(enabled.name == "true" and enabled.file == "00-enabled.xml" and enabled.enabled == true)
		assert(enabled.description == "Enabled description")
		assert(enabled.author == "Author" and enabled.version == "2.5" and enabled.contact == "Contact")
		enabled.author = "changed"
		assert(getModList()[2].author == "Author")

		local lib = loadmodlib("TESTLIB")
		assert(type(lib) == "function" and libRuns == nil)
		assert(lib() == 1 and lib() == 2)
		assert(loadmodlib("prefix", "TestLib")() == 3)
		assert(loadmodlib("TestLib\000ignored")() == 4)
		local fallback = {}
		assert(loadmodlib(fallback, "missing") == fallback)
		assert(select("#", loadmodlib("missing")) == 1 and loadmodlib("missing") == nil)
		assert(loadmodlib("Disabled") == nil)

		local err = loadmodlib("SEMICOLON")
		assert(type(err) == "string" and err:find('[string "local = 5"]:1:', 1, true) and err:find("near '='", 1, true), tostring(err))
		assert(select("#", loadmodlib("SEMICOLON")) == 1)
	`) {
		t.Fatal(f.takeLog())
	}
	if got := f.takeLog(); got != "" {
		t.Fatalf("library load diagnostics: %s", got)
	}
}

func TestDirectoryAndErrors(t *testing.T) {
	f := newFixture(t)
	f.write("data/root.lua", `order = order .. "R"`)
	f.write("data/probe/b.lua", `order = order .. "B"`)
	f.write("data/probe/a.lua", "\ufeff#!/usr/bin/lua\norder = order .. \"A\"")
	f.write("data/probe/c.txt", `error("text file")`)
	f.write("data/probe/.lua", `error("four-byte filename")`)
	f.write("data/probe/d.lua/inside.lua", `order = order .. "D"`)
	f.write("data/probe/First/nested.lua", `order = order .. "F"`)
	f.write("data/probe/UPPER.LUA", `error("uppercase extension")`)
	if err := os.Mkdir(filepath.Join(f.d.DataDir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write("mods/outside.lua", `order = "outside"`)
	f.write("data/stop/a.lua", `order = "first"`)
	f.write("data/stop/b.lua", `error("directory script failed")`)
	f.write("data/stop/c.lua", `order = "third"`)
	f.write("data/broken/a.lua", `local =`)
	f.d.EntityLookup = newFakeHost(nil)
	m := NewScriptManager(f.d)
	in := m.Actions.Interface()
	in.State().SetGlobal("absolute", lua.LString(f.d.ModsDir))
	if !in.LoadBuffer(`
		local marker = {}
		assert(errors(false) == false and errors(11, marker) == marker and errors(0) == 0)
		assert(errors() == nil)
		order = ""
		assert(dodirectory(".") and dodirectory("data/") and order == "RR")
		order = ""
		assert(dodirectory("probe") and dodirectory("data/probe/", nil) and order == "ABAB")
		assert(dodirectory("probe", false) and order == "ABABAB")
		assert(dodirectory("data\\probe\\", 0) and order == "ABABABABFD")
		assert(dodirectory("empty", true))
		assert(dodirectory("stop", true) == false and order == "first")
		order = ""
		assert(dodirectory(getDataDir() .. "probe/") and order == "AB")
		assert(dodirectory(getDataDir() .. "stop/") == false and order == "first")
		assert(dodirectory("broken") == false)
		for _, dir in ipairs({"", "probe/../empty", "probe\000", "volume:probe", absolute, "missing"}) do
			assert(dodirectory(dir) == false and order == "first")
		end
		assert(dodirectory() == false)
	`) {
		t.Fatal(f.takeLog())
	}
	f.wantLog("directory script failed", "broken", "(luaL_dodirectory) Failed to load directory stop.",
		"(luaL_dodirectory) Failed to load directory missing.")
	if !in.Errors || m.Spells.Interface().State().GetGlobal("order") != lua.LNil || f.d.Stack.Depth() != 0 {
		t.Fatal("the flag, the other VM, or the stack changed after loading")
	}
	in.Errors = false
	if !in.LoadBuffer(`assert(errors(true) == true and dodirectory("missing") == false)`) ||
		in.Errors || f.takeLog() != "" {
		t.Fatal("errors(true) changed the flag or emitted a diagnostic")
	}
}

func TestDirectoryWithCustomDataDir(t *testing.T) {
	f := newFixture(t)
	t.Chdir(f.dir)
	f.write("custom-pack/probe/a.lua", `runs = runs + 1`)
	f.write("custom-pack/custom-pack_x/probe/a.lua", `runs = runs + 1`)
	f.write("custom-pack/lib/empty.lua", `-- Empty library.`)
	f.write("mods/outside.lua", `runs = runs + 1`)
	f.d.DataDir = "custom-pack/"
	f.d.EntityLookup = newFakeHost(nil)
	m := NewScriptManager(f.d)
	in := m.Actions.Interface()
	in.State().SetGlobal("outside", lua.LString(f.d.ModsDir))
	if !in.LoadBuffer(`
		runs = 0
		local root = getDataDir()
		assert(dodirectory(root .. "/probe/"))
		assert(dodirectory("data/probe/") and runs == 2)
		for _, dir in ipairs({root:sub(1, -2) .. "_x/probe/", outside,
			root .. "probe/../probe/", root .. "probe:other/", root .. "probe\000/"}) do
			assert(dodirectory(dir) == false and runs == 2)
		end
	`) {
		t.Fatal(f.takeLog())
	}
}

func TestBootLoadDirectoryOrderAndFiltering(t *testing.T) {
	f := newFixture(t)
	f.write("mods/scripts/probe/b.lua", `order = order .. "B"`)
	f.write("mods/scripts/probe/a.lua", `order = "A"`)
	f.write("mods/scripts/probe/c.txt", `error("text file")`)
	f.write("mods/scripts/probe/.lua", `error("four-byte filename")`)
	f.write("mods/scripts/probe/d.lua/inside.lua", `error("nested file")`)
	f.write("mods/scripts/probe/target.txt", `order = order .. "L"`)
	dir := filepath.Join(f.dir, "mods", "scripts", "probe")
	in := NewScriptManager(f.d).Actions.Interface()
	if !in.LoadDirectory(dir) {
		t.Fatalf("boot directory load failed: %s", f.takeLog())
	}
	if got := in.GlobalString("order", ""); got != "AB" {
		t.Fatalf("boot load order = %q, want AB", got)
	}

	t.Run("links", func(t *testing.T) {
		for _, link := range [][2]string{{"target.txt", "c.lua"}, {"d.lua", "e.lua"}} {
			if err := os.Symlink(filepath.Join(dir, link[0]), filepath.Join(dir, link[1])); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("creating links requires Windows Developer Mode or privileges: %v", err)
				}
				t.Fatal(err)
			}
		}
		if !in.LoadDirectory(dir) {
			t.Fatalf("boot directory load failed: %s", f.takeLog())
		}
		if got := in.GlobalString("order", ""); got != "ABL" {
			t.Fatalf("boot load order = %q, want ABL", got)
		}
	})
}

func TestLoadModLibCString(t *testing.T) {
	f := newFixture(t)
	m := NewScriptManager(f.d)
	m.libMap["fixture"] = LibBlock{Second: "return 2^3\x00invalid"}
	in := m.Actions.Interface()
	if !in.LoadBuffer(`assert(loadmodlib("fixture")() == 8)`) {
		t.Fatal(f.takeLog())
	}
	if f.d.Stack.Depth() != 0 {
		t.Fatal("load retained an environment")
	}
}

func TestDoModLibLoadsConfigGlobals(t *testing.T) {
	w := newTestWorld(t)
	w.run(t, `
		config = nil
		_a = domodlib('FirstItems_Config')
		_s = config.storage
		_b = domodlib('nao_existe')
	`)
	in := w.m.CreatureEvents.Interface()
	if !in.GlobalBool("_a", false) || in.GlobalDouble("_s", 0) != 30001 || in.GlobalString("_b", "nil") != "nil" {
		t.Errorf("a=%v s=%v b=%q", in.GlobalBool("_a", false), in.GlobalDouble("_s", 0), in.GlobalString("_b", "nil"))
	}
}
