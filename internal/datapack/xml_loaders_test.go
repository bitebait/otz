// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
)

type fuzzXMLSeed struct{ main, entry string }

type fuzzXMLLoader func(t *testing.T, dir, path string, read datapack.XMLLoader) bool

func fuzzDatapackXML(f *testing.F, root string, seeds []fuzzXMLSeed, load fuzzXMLLoader) {
	f.Helper()
	f.Add("", "")
	f.Add("<"+root+">", "")
	f.Add("<"+root+"/>", "")
	for _, seed := range seeds {
		f.Add(seed.main, seed.entry)
	}
	dir := filepath.ToSlash(f.TempDir()) + "/"
	path := dir + root + "/" + root + ".xml"
	entryPath := dir + root + "/entry.xml"
	f.Fuzz(func(t *testing.T, body, entry string) {
		if len(body)+len(entry) > 8<<10 {
			t.Skip()
		}
		doc, err := tools.ParseXML(path, []byte(body))
		wantLoaded := err == nil && doc.Root.Name == root
		if wantLoaded && !boundedDatapackXML(root, doc.Root) {
			t.Skip()
		}

		read := func(file string) (*tools.XMLDoc, error) {
			switch {
			case file == path:
				return doc, err
			case file == entryPath && (root == "monsters" || root == "raids"):
				child, childErr := tools.ParseXML(file, []byte(entry))
				if childErr == nil && !boundedDatapackXML(root, child.Root) {
					t.Skip()
				}
				return child, childErr
			default:
				return nil, fs.ErrNotExist
			}
		}
		if loaded := load(t, dir, path, read); loaded != wantLoaded {
			t.Fatalf("%s loaded=%t; want %t", root, loaded, wantLoaded)
		}
	})
}

func FuzzSpellsXML(f *testing.F) {
	fuzzEventXML(f, "spells", `<spells><instant name="Levitate" words="exani hur" function="levitate"/></spells>`,
		func(d *script.Deps) eventXMLLoader { return script.NewSpells(d) })
}

func FuzzMovementsXML(f *testing.F) {
	fuzzEventXML(f, "movements", `<movements><movevent type="stepin" function="onstepinfield" itemid="100-102"/></movements>`,
		func(d *script.Deps) eventXMLLoader { return script.NewMoveEvents(d) })
}

func fuzzEventXML(f *testing.F, root, seed string, newLoader func(*script.Deps) eventXMLLoader) {
	f.Helper()
	fuzzDatapackXML(f, root, []fuzzXMLSeed{{main: seed}}, func(t *testing.T, dir, _ string, read datapack.XMLLoader) bool {
		stack := luavm.NewEnvStack(nil)
		loader := newLoader(&script.Deps{
			DataDir: dir, ReadXML: read, Stack: stack,
			Binder: script.NewBinder(script.BinderOptions{Stack: stack}), Items: new(items.Catalog),
		})
		defer loader.Interface().Close()
		loaded := loader.LoadFromXml()
		if loaded != loader.IsLoaded() || stack.Depth() != 0 {
			t.Fatal("loader left inconsistent state")
		}
		return loaded
	})
}
