// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/items"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var monShared struct {
	once  sync.Once
	cat   *items.Catalog
	err   error
	spell map[string]bool
	nilM  *Monsters
	nilW  []Warning
	hookM *Monsters
	hookW []Warning
	lerr  error
}

func monReal(t *testing.T) {
	t.Helper()
	needRef(t)
	otb := filepath.Join(refData, "items/items.otb")
	monShared.once.Do(func() {
		monShared.cat, _, monShared.err = items.Load(otb, filepath.Join(refData, "items/items.xml"),
			items.Options{SkipItemsVersion: true})
		if monShared.err != nil {
			return
		}
		path := filepath.Join(refData, "monster/monsters.xml")
		monShared.nilM, monShared.nilW, monShared.lerr = LoadMonsters(path, monShared.cat)
		if monShared.lerr != nil {
			return
		}
		spellXML, err := readReferenceXML(filepath.Join(refData, "spells/spells.xml"))
		if err != nil {
			monShared.lerr = err
			return
		}
		monShared.spell = monSpellSet(spellXML)
		monShared.hookM, monShared.hookW, monShared.lerr = LoadMonstersWith(path, monShared.cat,
			MonsterOptions{SpellExists: func(n string) bool { return monShared.spell[strings.ToLower(n)] }})
	})
	if monShared.err != nil {
		t.Fatal(monShared.err)
	}
	if monShared.lerr != nil {
		t.Fatal(monShared.lerr)
	}
}

type monEntry struct{ Name, File string }

func monEntries(t *testing.T, path string) []monEntry {
	t.Helper()
	var out []monEntry
	for _, k := range readEls(t, path).kids("monster") {
		out = append(out, monEntry{k.Attr["name"], k.Attr["file"]})
	}
	return out
}

func monSpellSet(root *referenceElement) map[string]bool {
	set := map[string]bool{}
	for _, k := range root.Kids {
		if k.Name == "instant" || k.Name == "rune" || k.Name == "conjure" {
			if n, ok := k.Attr["name"]; ok {
				set[strings.ToLower(n)] = true
			}
		}
	}
	return set
}

var monBuiltin = map[string]bool{
	"melee": true, "distance": true, "physical": true, "drown": true, "fire": true, "energy": true,
	"poison": true, "earth": true, "ice": true, "holy": true, "death": true, "lifedrain": true,
	"manadrain": true, "healing": true, "undefined": true, "speed": true, "outfit": true,
	"invisible": true, "drunk": true, "skills": true, "attributes": true, "firefield": true,
	"poisonfield": true, "energyfield": true, "firecondition": true, "energycondition": true,
	"drowncondition": true, "poisoncondition": true, "earthcondition": true, "freezecondition": true,
	"cursecondition": true, "dazzlecondition": true, "strength": true, "effect": true,
}

func TestMonsterRealCounts(t *testing.T) {
	monReal(t)
	path := filepath.Join(refData, "monster/monsters.xml")
	ents := monEntries(t, path)
	if len(ents) != 375 {
		t.Fatalf("entries from encoding/xml = %d", len(ents))
	}
	raw, _ := os.ReadFile(path)
	if n := len(regexp.MustCompile(`<monster\s`).FindAll(raw, -1)); n != 375 {
		t.Errorf("entries from regex = %d", n)
	}

	files := map[string]int{}
	names := map[string]int{}
	for _, e := range ents {
		files[e.File]++
		names[strings.ToLower(e.Name)]++
	}
	if len(files) != 372 {
		t.Errorf("distinct referenced files = %d, want 372", len(files))
	}
	shared := 0
	for _, c := range files {
		if c > 1 {
			shared += c - 1
		}
	}
	if shared != 3 {
		t.Errorf("entries that reuse a file = %d, want 3", shared)
	}
	for n, c := range names {
		if c != 1 {
			t.Errorf("duplicate name in monsters.xml: %s", n)
		}
	}

	onDisk := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(refData, "monster"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".xml") && filepath.Base(p) != "monsters.xml" {
			rel, _ := filepath.Rel(filepath.Join(refData, "monster"), p)
			onDisk[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if len(onDisk) != 373 {
		t.Errorf(".xml files on disk = %d, want 373", len(onDisk))
	}
	var unref []string
	for f := range onDisk {
		if files[f] == 0 {
			unref = append(unref, f)
		}
	}
	if len(unref) != 1 || unref[0] != "Bosses/handmaiden.xml" {
		t.Errorf("files without an entry = %v", unref)
	}

	var want []string
	for _, e := range ents {
		r := readEls(t, filepath.Join(refData, "monster", e.File))
		ok := r.Name == "monster"
		if _, has := r.Attr["name"]; !has {
			ok = false
		}
		for _, h := range r.kids("health") {
			if _, a := h.Attr["now"]; !a {
				ok = false
			}
			if _, a := h.Attr["max"]; !a {
				ok = false
			}
		}
		if ok {
			want = append(want, e.Name)
		}
	}
	if len(want) != 375 {
		t.Fatalf("monsters the original would load = %d, want 375", len(want))
	}
	for _, ms := range []*Monsters{monShared.nilM, monShared.hookM} {
		if ms.Len() != 375 {
			t.Fatalf("Len = %d", ms.Len())
		}
		i := 0
		ms.ForEach(func(mt *MonsterType) {
			if mt.RegisteredName != ents[i].Name || mt.ID != uint32(i+1) {
				t.Errorf("position %d: %q ID %d, want %q", i, mt.RegisteredName, mt.ID, ents[i].Name)
			}
			i++
		})
		n := 0
		for mt := range ms.All() {
			n++
			if ms.ByID(mt.ID) != mt || ms.Get(strings.ToUpper(mt.RegisteredName)) != mt {
				t.Errorf("lookup for %q", mt.RegisteredName)
			}
		}
		if n != 375 {
			t.Errorf("All returned %d", n)
		}
	}
	if ms := monShared.hookM; ms.Get("no such monster") != nil || ms.ByID(0) != nil || ms.ByID(376) != nil || ms.IDByName("x") != 0 {
		t.Error("Unknown monsters should return nil or zero on lookup")
	}
}

func TestMonsterRealWarnings(t *testing.T) {
	monReal(t)
	if len(monShared.hookW) != 0 {
		t.Errorf("with a spell registry: %d warnings: %v", len(monShared.hookW), monShared.hookW)
	}

	var want []string
	for _, e := range monEntries(t, filepath.Join(refData, "monster/monsters.xml")) {
		r := readEls(t, filepath.Join(refData, "monster", e.File))
		for _, sect := range []string{"attacks", "defenses"} {
			for _, s := range r.kids(sect) {
				for _, a := range s.Kids {
					if a.Name != "attack" && a.Name != "defense" {
						continue
					}
					nm := a.Attr["name"]
					if _, sc := a.Attr["script"]; sc || monBuiltin[strings.ToLower(nm)] {
						continue
					}
					want = append(want,
						"[Error - Monsters::deserializeSpell] "+e.Name+" - Unknown spell name: "+nm,
						"[Warning - Monsters::loadMonster] Cannot load spell. ("+filepath.ToSlash(filepath.Join(refData, "monster", e.File))+")")
				}
			}
		}
	}
	if len(want) != 16 {
		t.Fatalf("warnings expected from independent scan = %d, want 16", len(want))
	}
	if len(monShared.nilW) != len(want) {
		t.Fatalf("without a registry: %d warnings, want %d: %v", len(monShared.nilW), len(want), monShared.nilW)
	}
	for i, w := range monShared.nilW {
		if filepath.ToSlash(w.Msg) != want[i] {
			t.Errorf("warning %d:\n got  %s\n want %s", i, w.Msg, want[i])
		}
	}

	for _, n := range []string{"paralyze", "terra strike", "stone shower", "ultimate healing", "fireball", "soulfire", "divine missile", "energy strike"} {
		if !monShared.spell[n] {
			t.Errorf("spells.xml has no %q", n)
		}
	}
}

func monBool(s string) bool {
	s = strings.ToLower(s)
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return s == "yes" || s == "true" || n > 0
}

func monInt(s string) int32 {
	s = strings.TrimSpace(s)
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	v, _ := strconv.ParseInt(s[:i], 10, 64)
	return int32(v)
}

func (n *referenceElement) first(names ...string) (string, bool) {
	for _, a := range names {
		if v, ok := n.Attr[a]; ok {
			return v, true
		}
	}
	return "", false
}
