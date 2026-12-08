// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
)

func FuzzLoadDatapackXML(f *testing.F) {
	roots := [...]string{"monsters", "spells", "raids", "movements", "npc"}
	for i, root := range roots {
		f.Add(uint8(i), "<"+root+"/>", "")
		f.Add(uint8(i), "<"+root+">", "")
	}
	f.Add(uint8(0), `<monsters><monster file="entry.xml" name="Rat"/></monsters>`, `<monster name="Rat"><health now="20" max="20"/><loot><item id="100-102" chance="900"/></loot></monster>`)
	f.Add(uint8(1), `<spells><instant name="Levitate" words="exani hur" function="levitate"/></spells>`, "")
	f.Add(uint8(2), `<raids><raid file="entry.xml" name="Demo" interval2="5"/></raids>`, `<raid><announce delay="1000" message="Demo"/></raid>`)
	f.Add(uint8(3), `<movements><movevent type="stepin" function="onstepinfield" itemid="100-102"/></movements>`, "")
	f.Add(uint8(4), `<npc name="Demo"><health now="50" max="50"/><interaction><interact keywords="hi"><response text="Hello"/></interact></interaction></npc>`, "")

	dir := filepath.ToSlash(f.TempDir()) + "/"
	// A versioned OTB root with no item nodes is enough for the monster loader's fallback item.
	otb := append([]byte{0, 0, 0, 0, 0xfe, 0, 0, 0, 0, 0, 1, 140, 0, 3, 0, 0, 0, byte(items.ClientVersion860), 0, 0, 0, 0, 0, 0, 0}, make([]byte, 128)...)
	for name, data := range map[string][]byte{
		"items.otb":         append(otb, 0xff),
		"items.xml":         []byte("<items/>"),
		"randomization.xml": []byte("<randomization/>"),
	} {
		if err := os.WriteFile(dir+name, data, 0o600); err != nil {
			f.Fatal(err)
		}
	}
	catalog, _, err := items.Load(dir+"items.otb", dir+"items.xml", items.Options{})
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, kind uint8, body, entry string) {
		if len(body)+len(entry) > 8<<10 {
			t.Skip()
		}
		root := roots[int(kind)%len(roots)]
		path := dir + root + "/" + root + ".xml"
		entryPath := dir + root + "/entry.xml"

		doc, err := tools.ParseXML(path, []byte(body))
		loadedRoot := err == nil && doc.Root.Name == root
		if loadedRoot && !boundedDatapackXML(root, doc.Root) {
			t.Skip()
		}

		read := func(file string) (*tools.XMLDoc, error) {
			switch file {
			case path:
				return doc, err
			case entryPath:
				if root == "monsters" || root == "raids" {
					child, childErr := tools.ParseXML(file, []byte(entry))
					if childErr == nil && !boundedDatapackXML(root, child.Root) {
						t.Skip()
					}
					return child, childErr
				}
			}
			return nil, fs.ErrNotExist
		}

		var loaded bool
		switch root {
		case "monsters":
			result, _, err := datapack.LoadMonstersWith(path, catalog, datapack.MonsterOptions{ReadXML: read})
			loaded = err == nil && result != nil
		case "raids":
			result, _, err := datapack.LoadRaidsWith(path, datapack.RaidOptions{
				ReadXML:         read,
				ConfigureScript: func(datapack.RaidScriptSource) (bool, []datapack.Warning) { return false, nil },
			})
			loaded = err == nil && result != nil
		case "npc":
			result, _, err := datapack.LoadNpc(path, datapack.NpcOptions{ReadXML: read, DataDir: dir})
			loaded = err == nil && result != nil
		case "spells", "movements":
			stack := luavm.NewEnvStack(nil)
			deps := &script.Deps{DataDir: dir, ReadXML: read, Stack: stack, Binder: script.NewBinder(script.BinderOptions{Stack: stack})}
			var loader eventXMLLoader
			if root == "spells" {
				loader = script.NewSpells(deps)
			} else {
				loader = script.NewMoveEvents(deps)
			}
			defer loader.Interface().Close()
			loaded = loader.LoadFromXml()
			if loaded != loader.IsLoaded() || stack.Depth() != 0 {
				t.Fatalf("%s loader left inconsistent state", root)
			}
		}
		if loaded != loadedRoot {
			t.Fatalf("%s load = %t, want %t for this root", root, loaded, loadedRoot)
		}
	})
}

func boundedDatapackXML(kind string, root *tools.XMLNode) bool {
	// Expand only bounded ID ranges and keep fuzzed references inside the fixture.
	budget := int64(512)
	nodes := []*tools.XMLNode{root}
	for len(nodes) > 0 {
		node := nodes[len(nodes)-1]
		nodes = append(nodes[:len(nodes)-1], node.Children...)
		switch kind {
		case "monsters":
			budget -= datapackRangeCost(node, "id", "ids")
		case "npc":
			if node.Name == "include" {
				file, _ := node.ReadString("file")
				if strings.ContainsAny(file, "/\\:") {
					return false
				}
			}
		case "spells", "movements":
			event, _ := node.ReadString("event")
			if _, scriptFile := node.ReadString("script"); scriptFile || tools.AsLowerCaseString(event) == "script" {
				return false
			}
			if kind != "movements" {
				continue
			}
			budget -= datapackRangeCost(node, "itemid", "uniqueid", "actionid", "aid")
			for _, pair := range [][2]string{{"fromid", "toid"}, {"fromuid", "touid"}, {"fromaid", "toaid"}} {
				from, hasFrom := node.ReadString(pair[0])
				to, hasTo := node.ReadString(pair[1])
				if !hasFrom || !hasTo {
					continue
				}
				starts := strings.Split(from, ";")
				ends := strings.Split(to, ";")
				if len(starts) == len(ends) {
					for i, start := range starts {
						budget -= max(0, int64(tools.Atoi(ends[i]))-int64(tools.Atoi(start)))
					}
				}
			}
		}
		if budget < 0 {
			return false
		}
	}
	return true
}

func datapackRangeCost(node *tools.XMLNode, attrs ...string) int64 {
	var cost int64
	for _, attr := range attrs {
		val, ok := node.ReadString(attr)
		if !ok {
			continue
		}
		for _, part := range strings.Split(val, ";") {
			if start, end, ok := strings.Cut(part, "-"); ok {
				end, _, _ = strings.Cut(end, "-")
				cost += max(0, int64(tools.Atoi(end))-int64(tools.Atoi(start)))
			}
		}
	}
	return cost
}
