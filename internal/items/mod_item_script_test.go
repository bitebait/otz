// SPDX-License-Identifier: GPL-3.0-or-later

package items_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
)

const (
	refRoot = "../../reference/3777"
	refData = refRoot + "/data/"
	refMods = refRoot + "/mods/"
)

func loadModsWith(t *testing.T, handler func(cat *items.Catalog) func(p *tools.XMLNode, id int32)) (*items.Catalog, script.ModStats, string) {
	t.Helper()
	if _, err := os.Stat(refRoot); os.IsNotExist(err) {
		t.Skip("reference/3777 is required for the original item mod")
	} else if err != nil {
		t.Fatal(err)
	}
	cat, _, err := items.Load(refData+"items/items.otb", refData+"items/items.xml",
		items.Options{SkipItemsVersion: true, RandomizeTiles: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, sub := range []string{"data/lib", "mods/scripts", "data/actions/scripts"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src, err := filepath.Abs(refMods + "highscorebook.xml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, filepath.Join(dir, "mods", "highscorebook.xml")); err != nil {
		t.Fatal(err)
	}
	log := &bytes.Buffer{}
	stack := luavm.NewEnvStack(log)
	d := &script.Deps{
		DataDir: filepath.Join(dir, "data") + "/",
		ModsDir: filepath.Join(dir, "mods") + "/",
		Stack:   stack,
		Binder:  script.NewBinder(script.BinderOptions{Stack: stack, Stdout: log, Clog: log, Cerr: log}),
		Items:   cat,
	}
	m := script.NewScriptManager(d)
	m.Handlers.Item = handler(cat)
	m.Actions.LoadFromXml()
	log.Reset()
	if !m.LoadMods() {
		t.Fatalf("LoadMods: %s", log)
	}
	return cat, m.ModStats(), log.String()
}

func TestModItemRenamesHighscoreBook(t *testing.T) {
	cat, ms, log := loadModsWith(t, func(cat *items.Catalog) func(*tools.XMLNode, int32) {
		return func(p *tools.XMLNode, id int32) { cat.ParseModItem(p, uint32(id)) }
	})
	t.Logf("mods: %+v\n%s", ms, log)
	if ms.Loaded != 1 {
		t.Fatalf("mod failed to load: %+v", ms)
	}
	it := cat.Get(1981)
	if it.Name != "highscore book" || it.Article != "a" {
		t.Errorf("item 1981 = %q (article %q), want \"highscore book\" (article \"a\")", it.Name, it.Article)
	}
	if id := cat.IDByName("highscore book"); id != 1981 {
		t.Errorf("IDByName(highscore book) = %d, want 1981", id)
	}
}
