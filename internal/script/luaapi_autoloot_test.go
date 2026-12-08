// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

type testAutoLootPlayer struct {
	Player
	active bool
	ids    []uint16
	bad    bool
}

func (p *testAutoLootPlayer) AutoLootGet() (bool, []uint16, bool) {
	return p.active, p.ids, !p.bad
}

func (p *testAutoLootPlayer) AutoLootSetEnabled(active bool) bool {
	p.active = active
	return true
}

func (p *testAutoLootPlayer) AutoLootAdd(id uint16) bool {
	p.ids = append(p.ids, id)
	return true
}

func (p *testAutoLootPlayer) AutoLootRemove(id uint16) bool {
	if i := slices.Index(p.ids, id); i >= 0 {
		p.ids = slices.Delete(p.ids, i, i+1)
	}
	return true
}

type testAutoLootHost struct {
	EntityLookupHost
	WorldAdminHost
	player *testAutoLootPlayer
	calls  []string
}

func (h *testAutoLootHost) CreatureByID(cid uint32) Creature {
	if cid == h.player.ID() {
		return h.player
	}
	return nil
}

func (p *testAutoLootPlayer) AsPlayer() Player { return p }

func (h *testAutoLootHost) TalkFunction(name string, c Creature, words, param string) bool {
	h.calls = append(h.calls, name+" "+words+" "+param)
	return c == h.player
}

func TestAutoLootLuaAndTalk(t *testing.T) {
	d, log := realDeps(t)
	d.DataDir = t.TempDir() + "/"
	if err := os.Mkdir(d.DataDir+"lib", 0o700); err != nil {
		t.Fatal(err)
	}
	const cid = 0x10000001
	p := &testAutoLootPlayer{Player: newFakePlayer(cid, "Tester", testPos)}
	h := &testAutoLootHost{player: p}
	d.EntityLookup, d.WorldAdmin = h, h
	NewScriptRuntime(d)
	talk := NewTalkActions(d)
	t.Cleanup(talk.Close)
	in := talk.Interface()
	run := func(s string) {
		t.Helper()
		if !in.LoadBuffer("local cid=0x10000001\n" + s) {
			t.Fatalf("Lua: %s", log)
		}
	}
	run(`assert(autoLoot == nil)`)
	if talk.onPlayerSay(p, 0, "!autoloot on", false) {
		t.Fatal("stock profile handled !autoloot")
	}
	cfgPath := filepath.Join(d.DataDir, "config.lua")
	if err := os.WriteFile(cfgPath, []byte("autoLootEnabled = true"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	d.Config = cfg
	talk.clear()
	run(`
		assert(select("#", autoLoot.get(cid+1)) == 1 and autoLoot.get(cid+1) == nil)
		assert(autoLoot.setEnabled(cid + 2^32, true) == false)
		assert(autoLoot.setEnabled(cid, 1) == false)
		assert(autoLoot.setEnabled(cid, true) == true)
		assert(autoLoot.add(cid, 65537) == false)
		assert(autoLoot.add(cid, 10.5) == false)
		assert(autoLoot.add(cid, "11") == false)
		assert(autoLoot.add(cid, 11) == true and autoLoot.add(cid, 12) == true)
		local active, ids = autoLoot.get(cid)
		assert(active and #ids == 2 and ids[1] == 11 and ids[2] == 12)
		ids[1] = 22
		assert(select(2, autoLoot.get(cid))[1] == 11)
		assert(autoLoot.remove(cid, 11) and select(2, autoLoot.get(cid))[1] == 12)
	`)
	p.bad = true
	run(`assert(select("#", autoLoot.get(cid)) == 1 and autoLoot.get(cid) == nil)`)
	if !talk.onPlayerSay(p, 0, "!autoloot add 11", false) || !slices.Equal(h.calls, []string{"autoloot !autoloot add 11"}) {
		t.Fatalf("native dispatch = %v", h.calls)
	}
	xml, err := tools.ParseXML("talk.xml", []byte(`<talkaction words="!AutoLoot" sensitive="no" event="script"><![CDATA[return true]]></talkaction>`))
	if err != nil || !talk.ParseEventNode(xml.Root, "", false) {
		t.Fatalf("datapack command load: %v, %s", err, log)
	}
	if !strings.Contains(log.String(), "Datapack talkaction \"!AutoLoot\"") {
		t.Fatalf("command collision not identified: %s", log)
	}
	if !talk.onPlayerSay(p, 0, "!autoloot on", false) || len(h.calls) != 1 {
		t.Fatalf("datapack command lost priority: native calls %v", h.calls)
	}
	log.Reset()
	run(`autoLoot.add = function() return "datapack" end`)
	run(`assert(autoLoot.add() == "datapack")`)
	if !strings.Contains(log.String(), "Datapack Lua global autoLoot") {
		t.Fatalf("Lua function collision not identified: %s", log)
	}
	if err := os.WriteFile(d.DataDir+"lib/autoloot.lua", []byte("autoLoot = {datapack=true}"), 0o600); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	talk.clear()
	run(`assert(autoLoot.datapack and autoLoot.get == nil)`)
	if !strings.Contains(log.String(), "Datapack Lua global autoLoot") {
		t.Fatalf("Lua collision not identified: %s", log)
	}
}

func TestAutoLootApplyModItems(t *testing.T) {
	d, _ := realDeps(t)
	cat := d.Items.(*items.Catalog)
	dir := t.TempDir() + "/"
	for name, body := range map[string]string{
		"enabled.xml":  `<mod name="enabled" enabled="yes"><item id="20005" name="mod currency"/></mod>`,
		"disabled.xml": `<mod name="disabled" enabled="no"><item id="20006" name="disabled currency"/></mod>`,
	} {
		if err := os.WriteFile(dir+name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := cat.Element(6)
	if err := ApplyModItems(dir, cat); err != nil {
		t.Fatal(err)
	}
	if item := cat.Element(5); item == nil || item.Name != "mod currency" || cat.Element(6) != before {
		t.Fatalf("catalog did not apply only enabled mods: %+v", item)
	}
}
