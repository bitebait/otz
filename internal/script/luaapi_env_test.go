// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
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
	f.write("mods/scripts/probe/b.lua", `order = order .. "B"`)
	f.write("mods/scripts/probe/a.lua", `order = order .. "A"`)
	f.write("mods/scripts/probe/c.txt", `error("text file")`)
	f.write("mods/scripts/probe/.lua", `error("four-byte filename")`)
	f.write("mods/scripts/probe/d.lua/inside.lua", `error("nested file")`)
	f.write("mods/scripts/probe/target.txt", `order = order .. "L"`)
	f.write("mods/scripts/probea.lua", `order = order .. "X"`)
	f.write("mods/scripts/probeb.lua", `order = order .. "Y"`)
	f.write("mods/scripts/probec.lua", `order = order .. "Z"`)
	if err := os.Symlink("target.txt", filepath.Join(f.dir, "mods/scripts/probe/c.lua")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d.lua", filepath.Join(f.dir, "mods/scripts/probe/e.lua")); err != nil {
		t.Fatal(err)
	}
	f.write("data/stop/a.lua", `order = "first"`)
	f.write("data/stop/b.lua", `error("directory script failed")`)
	f.write("data/stop/c.lua", `order = "third"`)
	f.write("data/no-suffix/z.lua", `error("must not run without a trailing slash")`)
	m := NewScriptManager(f.d)
	in := m.Actions.Interface()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.Rel(cwd, filepath.Join(f.dir, "mods/scripts/probe"))
	if err != nil {
		t.Fatal(err)
	}
	in.State().SetGlobal("probe", lua.LString(dir))
	in.State().SetGlobal("stop", lua.LString(f.d.DataDir+"stop/"))
	in.State().SetGlobal("noSuffix", lua.LString(f.d.DataDir+"no-suffix"))
	if !in.LoadBuffer(`
		local marker = {}
		assert(errors(false) == false and errors(11, marker) == marker and errors(0) == 0)
		assert(errors() == nil)
		order = ""
		assert(dodirectory(probe .. "/") and order == "ABL")
		order = ""
		assert(dodirectory(probe) and order == "XYZ")
		assert(dodirectory(stop) == false and order == "first")
		assert(dodirectory(noSuffix) == false)
		assert(dodirectory(probe .. "/missing/") == false)
	`) {
		t.Fatal(f.takeLog())
	}
	f.wantLog("directory script failed", "(luaL_dodirectory) Failed to load directory "+f.d.DataDir+"stop/.",
		"cannot open "+f.d.DataDir+"no-suffixz.lua", "(luaL_dodirectory) Failed to load directory "+dir+"/missing/.")
	if !in.Errors || m.Spells.Interface().State().GetGlobal("order") != lua.LNil || f.d.Stack.Depth() != 0 {
		t.Fatal("the flag, the other VM, or the stack changed after loading")
	}
	in.Errors = false
	if !in.LoadBuffer(`assert(errors(true) == true and dodirectory(probe .. "/missing/") == false)`) ||
		in.Errors || f.takeLog() != "" {
		t.Fatal("errors(true) changed the flag or emitted a diagnostic")
	}
	in.State().SetGlobal("order", lua.LString(""))
	if !in.LoadDirectory(filepath.Join(f.dir, "mods/scripts/probe")) || in.GlobalString("order", "") != "ABL" {
		t.Fatal(f.takeLog())
	}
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
